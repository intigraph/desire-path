package store

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/scbrown/desire-path/internal/model"
)

// AgyCompletion binds the validated event and policy to the deterministic
// row IDs reserved by ingestion. Only the identity and MAC go into SQLite.
type AgyCompletion struct {
	Version, Source, Session, Call, Outcome        string
	Invocation, Desire, Companion, CompanionDesire string
	CompanionLink                                  string
	PolicyFingerprint                              [sha256.Size]byte
	Policy                                         json.RawMessage
}

type manifest struct {
	Invocations map[string][]any
	Desires     map[string][]any
}

func newManifest() manifest {
	return manifest{make(map[string][]any), make(map[string][]any)}
}

var errEvidence = errors.New("unconfirmed AGY completion evidence")

// The only writes AGY ingestion needs. AGY has no transcript to settle.
type completionWriter struct {
	Store
	tx          *sql.Tx
	expected    manifest
	recoveryErr error
}

func (w *completionWriter) RecordInvocation(ctx context.Context, inv model.Invocation) error {
	if inv.Source == "agy" {
		var meta map[string]json.RawMessage
		if json.Unmarshal(inv.Metadata, &meta) != nil || meta["redacted_credentials"] != nil || meta["no_store"] != nil || meta["tool_input_omitted"] != nil {
			return errEvidence
		}
	}
	values := invocationValues(inv)
	w.expected.Invocations[inv.ID] = values
	return insertInvocation(ctx, w.tx, values)
}

func (w *completionWriter) RecordDesire(ctx context.Context, d model.Desire) error {
	values := desireValues(d)
	w.expected.Desires[d.ID] = values
	return insertDesire(ctx, w.tx, values)
}

func (w *completionWriter) DetectAndRecordRecovery(ctx context.Context, inv model.Invocation) error {
	w.recoveryErr = detectRecovery(ctx, w.tx, inv)
	return w.recoveryErr
}

func (c AgyCompletion) mac(key, raw []byte, m manifest) ([]byte, error) {
	data, err := json.Marshal([]any{c, m})
	if err != nil {
		return nil, err
	}
	h := hmac.New(sha256.New, key)
	// Hash writes never fail. Frame the exact stdin separately from canonical JSON.
	h.Write([]byte("dp/agy-receipt/hmac-sha256/v1\x00"))
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(raw))))
	h.Write(raw)
	h.Write(data)
	return h.Sum(nil), nil
}

// Include rows found by identity as well as by reserved ID. An unrelated ID
// with the same call or companion link must invalidate the entire manifest.
type evidenceQuery struct {
	table, columns, session, id, companion string
	dest                                   map[string][]any
}

func (c AgyCompletion) snapshot(ctx context.Context, tx *sql.Tx) (manifest, error) {
	m := newManifest()
	for _, q := range []evidenceQuery{
		{"invocations", invocationColumns, "instance_id", c.Invocation, c.Companion, m.Invocations},
		{"desires", desireColumns, "session_id", c.Desire, c.CompanionDesire, m.Desires},
	} {
		if err := q.read(ctx, tx, c); err != nil {
			return manifest{}, err
		}
	}
	return m, nil
}

func (q evidenceQuery) read(ctx context.Context, tx *sql.Tx, c AgyCompletion) error {
	rows, err := tx.QueryContext(ctx, `SELECT `+q.columns+` FROM `+q.table+`
 WHERE CAST(id AS TEXT) IN (?,?) OR (CAST(source AS TEXT)=? AND CAST(`+q.session+` AS TEXT)=? AND EXISTS
 (SELECT 1 FROM json_each(metadata) WHERE key='tool_use_id' AND CAST(value AS TEXT)=?))
 OR EXISTS
 (SELECT 1 FROM json_each(metadata) WHERE key=? AND CAST(value AS TEXT)=?) LIMIT 3`,
		q.id, q.companion, c.Source, c.Session, c.Call, c.CompanionLink, c.Invocation)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	for rows.Next() {
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		// Reject storage classes and invalid strings that could alias JSON values.
		for _, v := range values {
			switch x := v.(type) {
			case nil, int64:
			case string:
				if !utf8.ValidString(x) {
					return errEvidence
				}
			default:
				return errEvidence
			}
		}
		id, ok := values[0].(string)
		if !ok || (id != q.id && id != q.companion) || q.dest[id] != nil {
			return errEvidence
		}
		q.dest[id] = values
	}
	return rows.Err()
}

func (c AgyCompletion) proof(ctx context.Context, tx *sql.Tx) ([]byte, error) {
	// SQLite permits byte-identical TEXT and BLOB keys to coexist. Probe
	// both forms through the primary key, but accept only one all-TEXT key.
	var n, canonical int
	var tag any
	err := tx.QueryRowContext(ctx, `SELECT count(*),
 count(*) FILTER (WHERE typeof(version)='text' AND typeof(source)='text'
 AND typeof(session)='text' AND typeof(call)='text'), tag
 FROM agy_completions
 WHERE version IN (?1, CAST(?1 AS BLOB)) AND source IN (?2, CAST(?2 AS BLOB))
 AND session IN (?3, CAST(?3 AS BLOB)) AND call IN (?4, CAST(?4 AS BLOB))`,
		c.Version, c.Source, c.Session, c.Call).Scan(&n, &canonical, &tag)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	proof, ok := tag.([]byte)
	if n != 1 || canonical != 1 || !ok || len(proof) != sha256.Size {
		return nil, errEvidence
	}
	return proof, nil
}

// CompleteAgy serializes first delivery and verification with BEGIN IMMEDIATE.
// A retry never calls write, even when verification fails.
func (c AgyCompletion) CompleteAgy(ctx context.Context, path string, key, raw []byte, write func(Store) error) error {
	if len(key) != 32 || c.CompanionLink == "" || c.PolicyFingerprint == ([sha256.Size]byte{}) {
		return errEvidence
	}
	s, err := newCurrent(path, true)
	if err != nil {
		return err
	}
	defer s.Close()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // no-op after commit
	if version, err := readVersion(ctx, tx); err != nil || version != schemaVersion {
		return errEvidence
	}
	// Keep the extension local to opted-in databases. Ordinary hooks still
	// work on existing current stores without a migration.
	exists, err := hasTable(ctx, tx, "agy_completions")
	if err != nil {
		return err
	}
	if !exists {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE agy_completions (
 version TEXT NOT NULL,source TEXT NOT NULL,session TEXT NOT NULL,call TEXT NOT NULL,
 tag BLOB NOT NULL, PRIMARY KEY(version,source,session,call)) WITHOUT ROWID`); err != nil {
			return err
		}
	}
	tag, err := c.proof(ctx, tx)
	if err != nil {
		return err
	}
	rows, err := c.snapshot(ctx, tx)
	if err != nil {
		return err
	}
	if tag == nil {
		if len(rows.Invocations)+len(rows.Desires) != 0 {
			return errEvidence
		}
		// A later success can retain the only trace of a deleted failure.
		// Never reassign either reserved desire ID to a new event.
		var referenced bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
 SELECT 1 FROM recoveries WHERE CAST(desire_id AS TEXT) IN (?,?))`, c.Desire, c.CompanionDesire).Scan(&referenced); err != nil {
			return err
		}
		if referenced {
			return errEvidence
		}
		w := &completionWriter{tx: tx, expected: newManifest()}
		if err := write(w); err != nil {
			return err
		}
		if w.recoveryErr != nil {
			return w.recoveryErr
		}
		expected, err := c.mac(key, raw, w.expected)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO agy_completions(version,source,session,call,tag) VALUES(?,?,?,?,?)`,
			c.Version, c.Source, c.Session, c.Call, expected); err != nil {
			return err
		}
		tag, err = c.proof(ctx, tx)
		if err != nil || !hmac.Equal(tag, expected) {
			return errEvidence
		}
		rows, err = c.snapshot(ctx, tx)
		if err != nil {
			return err
		}
	}
	actual, err := c.mac(key, raw, rows)
	if err != nil || rows.Invocations[c.Invocation] == nil || !hmac.Equal(actual, tag) {
		return errEvidence
	}
	return tx.Commit()
}
