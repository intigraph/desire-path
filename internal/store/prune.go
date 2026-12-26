package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ResponseKeys are the metadata members that carry a call's response text.
// Pruning drops these and nothing else: the row, its tool_input, its sizes
// and its counts stay.
var ResponseKeys = []string{"tool_response", "tool_output", "result", "aggregated_output", "output", "stdout", "stderr"}

// ErrRowsRenumbered says the database was rebuilt or changed its schema since
// PruneOptions.MaxInvocationRowID was read, so rows may have other rowids.
var ErrRowsRenumbered = errors.New("the database was vacuumed or migrated since its rows were numbered")

// PruneOptions selects the rows whose response text PruneResponses drops.
type PruneOptions struct {
	// Before must precede Now. Only rows recorded before Before are eligible.
	Before time.Time
	// MaxInvocationRowID, when positive, leaves invocations with a larger
	// rowid untouched: rows written after an export saw the table. Negative
	// leaves every invocation untouched; 0 sets no bound.
	MaxInvocationRowID int64
	// SchemaVersion, when not 0, is the SchemaVersion under which
	// MaxInvocationRowID was read. Under another one the rowid bound is
	// meaningless, and the prune stops with ErrRowsRenumbered.
	SchemaVersion int64
	// DryRun counts what would change and writes nothing.
	DryRun bool
	// Now is recorded on each pruned row as response_pruned.
	Now time.Time
}

// PruneResult reports what PruneResponses touched.
type PruneResult struct {
	Invocations int `json:"invocations"`
	Desires     int `json:"desires"`
	// MetadataBytesBefore and MetadataBytesAfter are the summed metadata
	// lengths of the touched rows.
	MetadataBytesBefore int64 `json:"metadata_bytes_before"`
	MetadataBytesAfter  int64 `json:"metadata_bytes_after"`
	// ResponseBytes is the response text dropped.
	ResponseBytes int64 `json:"response_bytes"`
}

// prunePage is the width of one page in rowids. A page reads at most this
// many rows, whether or not they match.
const prunePage = 500

// prunePause is the rest between pages, so a hook waiting on the lock gets
// it. Tests set it to 0.
var prunePause = 50 * time.Millisecond

// prunePageRead, when set, runs after a successful page releases its lock.
// Tests use it to count pages and synchronize writes between them.
var prunePageRead func(table string, lo, hi int64)

// PruneResponses drops the response text (ResponseKeys) from the metadata of
// invocations and desires recorded before opts.Before. Each touched row keeps
// everything else and gains <key>_bytes, the size of what was dropped (unless
// the row already records it), and response_pruned, the time of the prune.
// Each table is walked by rowid range, prunePage rowids a page, up to its
// largest rowid, also in a dry run: a page never reads more than prunePage
// rows, however few of them match. A page is read and rewritten in one
// transaction, and pages are prunePause apart, so a running hook waits for
// at most one page.
func (s *SQLiteStore) PruneResponses(ctx context.Context, opts PruneOptions) (PruneResult, error) {
	var res PruneResult
	if opts.Before.IsZero() {
		return res, fmt.Errorf("prune: no cutoff time")
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if !opts.Before.Before(opts.Now) {
		return res, fmt.Errorf("prune: the cutoff %s must be strictly before now", opts.Before.UTC().Format(time.RFC3339))
	}
	if opts.SchemaVersion != 0 {
		// Checked here for both tables, and again in each page of
		// invocations under its lock.
		v, err := s.SchemaVersion(ctx)
		if err != nil {
			return res, fmt.Errorf("prune: %w", err)
		}
		if v != opts.SchemaVersion {
			return res, ErrRowsRenumbered
		}
	}
	if opts.MaxInvocationRowID >= 0 {
		n, err := s.pruneTable(ctx, "invocations", opts, opts.MaxInvocationRowID, &res)
		if err != nil {
			return res, err
		}
		res.Invocations = n
	}
	n, err := s.pruneTable(ctx, "desires", opts, 0, &res)
	if err != nil {
		return res, err
	}
	res.Desires = n
	return res, nil
}

func (s *SQLiteStore) pruneTable(ctx context.Context, table string, opts PruneOptions, maxRowID int64, res *PruneResult) (int, error) {
	var top sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT max(rowid) FROM `+table).Scan(&top); err != nil {
		return 0, fmt.Errorf("prune %s: %w", table, err)
	}
	last := top.Int64
	if maxRowID > 0 && maxRowID < last {
		last = maxRowID
	}
	touched := 0
	for lo := int64(0); lo < last; lo += prunePage {
		if lo > 0 && prunePause > 0 {
			select {
			case <-ctx.Done():
				return touched, ctx.Err()
			case <-time.After(prunePause):
			}
		}
		hi := min(lo+prunePage, last)
		n, err := s.prunePage(ctx, table, opts, lo, hi, res)
		touched += n
		if err != nil {
			return touched, err
		}
		if prunePageRead != nil {
			prunePageRead(table, lo, hi)
		}
	}
	return touched, nil
}

// prunePage drops response text from the matching rows with lo < rowid <= hi.
// Outside a dry run the read and the rewrite share one write transaction, so
// no other writer can change a row between them.
func (s *SQLiteStore) prunePage(ctx context.Context, table string, opts PruneOptions, lo, hi int64, res *PruneResult) (int, error) {
	before := opts.Before.UTC()
	// Stored timestamps are UTC RFC 3339 with a variable fraction, so string
	// order is not time order within a second: the prefilter compares whole
	// seconds and each row's time is then compared exactly.
	second := before.Format("2006-01-02T15:04:05")
	var has []string
	for _, k := range ResponseKeys {
		has = append(has, "json_type(metadata, '$."+k+"') IS NOT NULL")
	}
	q := `SELECT rowid, timestamp, metadata FROM ` + table + `
WHERE rowid > ? AND rowid <= ? AND substr(timestamp, 1, 19) <= ?
  AND metadata IS NOT NULL AND json_valid(metadata) AND (` + strings.Join(has, " OR ") + `)`
	pruned := opts.Now.UTC().Format(time.RFC3339)

	conn, err := s.db.Conn(ctx)
	if err != nil {
		return 0, fmt.Errorf("prune %s: %w", table, err)
	}
	defer conn.Close()
	if !opts.DryRun {
		// IMMEDIATE takes the write lock before the read, waiting under the
		// busy timeout, instead of failing on a later lock upgrade.
		if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
			return 0, fmt.Errorf("prune %s: %w", table, err)
		}
		defer conn.ExecContext(context.Background(), `ROLLBACK`) //nolint:errcheck // no-op after COMMIT
	}
	if opts.SchemaVersion != 0 && table == "invocations" {
		v, err := readSchemaVersion(ctx, conn)
		if err != nil {
			return 0, fmt.Errorf("prune %s: %w", table, err)
		}
		if v != opts.SchemaVersion {
			return 0, fmt.Errorf("prune %s: %w", table, ErrRowsRenumbered)
		}
	}
	rows, err := conn.QueryContext(ctx, q, lo, hi, second)
	if err != nil {
		return 0, fmt.Errorf("prune %s: %w", table, err)
	}
	var page []prunedRow
	var r PruneResult
	for rows.Next() {
		var rowid int64
		var ts, meta string
		if err := rows.Scan(&rowid, &ts, &meta); err != nil {
			rows.Close()
			return 0, fmt.Errorf("prune %s: %w", table, err)
		}
		at, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil || !at.Before(before) {
			continue
		}
		out, dropped, ok := dropResponses([]byte(meta), pruned)
		if !ok {
			continue
		}
		r.MetadataBytesBefore += int64(len(meta))
		r.MetadataBytesAfter += int64(len(out))
		r.ResponseBytes += dropped
		page = append(page, prunedRow{rowid, out})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, fmt.Errorf("prune %s: %w", table, err)
	}
	if !opts.DryRun {
		for _, p := range page {
			if _, err := conn.ExecContext(ctx, `UPDATE `+table+` SET metadata = ? WHERE rowid = ?`, string(p.meta), p.rowid); err != nil {
				return 0, fmt.Errorf("prune %s: %w", table, err)
			}
		}
		if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
			return 0, fmt.Errorf("prune %s: %w", table, err)
		}
	}
	res.MetadataBytesBefore += r.MetadataBytesBefore
	res.MetadataBytesAfter += r.MetadataBytesAfter
	res.ResponseBytes += r.ResponseBytes
	return len(page), nil
}

type prunedRow struct {
	rowid int64
	meta  []byte
}

// dropResponses removes ResponseKeys from a metadata object, recording each
// dropped value's size as <key>_bytes (unless already recorded) and the prune
// time as response_pruned. ok is false when there is nothing to drop.
func dropResponses(meta []byte, pruned string) (out []byte, dropped int64, ok bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(meta, &m) != nil || m == nil {
		return nil, 0, false
	}
	for _, k := range ResponseKeys {
		v, present := m[k]
		if !present {
			continue
		}
		delete(m, k)
		dropped += int64(len(v))
		if _, recorded := m[k+"_bytes"]; !recorded {
			m[k+"_bytes"], _ = json.Marshal(len(v))
		}
		ok = true
	}
	if !ok {
		return nil, 0, false
	}
	m["response_pruned"], _ = json.Marshal(pruned)
	out, err := json.Marshal(m)
	if err != nil {
		return nil, 0, false
	}
	return out, dropped, true
}

// MaxInvocationRowID returns the largest invocation rowid, 0 when empty.
func (s *SQLiteStore) MaxInvocationRowID(ctx context.Context) (int64, error) {
	var id sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT max(rowid) FROM invocations`).Scan(&id); err != nil {
		return 0, fmt.Errorf("max invocation rowid: %w", err)
	}
	return id.Int64, nil
}

// SchemaVersion returns SQLite's schema_version, which every VACUUM and every
// schema change increments in the same commit. While it is unchanged, no
// VACUUM has renumbered a row.
func (s *SQLiteStore) SchemaVersion(ctx context.Context) (int64, error) {
	return readSchemaVersion(ctx, s.db)
}

func readSchemaVersion(ctx context.Context, q queryRower) (int64, error) {
	var v int64
	if err := q.QueryRowContext(ctx, `PRAGMA schema_version`).Scan(&v); err != nil {
		return 0, fmt.Errorf("schema_version: %w", err)
	}
	return v, nil
}

// SizeInfo is the database's allocated and free space.
type SizeInfo struct {
	Bytes     int64 `json:"bytes"`
	FreeBytes int64 `json:"free_bytes"`
}

// Size reports the database size from its page counts. Freed pages stay in
// the file until Vacuum.
func (s *SQLiteStore) Size(ctx context.Context) (SizeInfo, error) {
	var pages, free, size int64
	if err := s.db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return SizeInfo{}, fmt.Errorf("page_count: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&free); err != nil {
		return SizeInfo{}, fmt.Errorf("freelist_count: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&size); err != nil {
		return SizeInfo{}, fmt.Errorf("page_size: %w", err)
	}
	return SizeInfo{Bytes: pages * size, FreeBytes: free * size}, nil
}

// Vacuum rebuilds the database file so freed pages are returned to the disk.
// It needs free space about the size of the database and holds the write
// lock while it runs. It may change the rowids of invocations and desires.
func (s *SQLiteStore) Vacuum(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("vacuum: %w", err)
	}
	return nil
}
