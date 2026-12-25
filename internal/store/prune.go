package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ResponseKeys are the metadata members that carry a call's response text.
// Pruning drops these and nothing else: the row, its tool_input, its sizes
// and its counts stay.
var ResponseKeys = []string{"tool_response", "tool_output", "result", "aggregated_output", "output", "stdout", "stderr"}

// PruneOptions selects the rows whose response text PruneResponses drops.
type PruneOptions struct {
	// Before drops response text of rows recorded strictly before it.
	Before time.Time
	// MaxInvocationRowID, when positive, leaves invocations with a larger
	// rowid untouched: rows written after an export saw the table. Negative
	// leaves every invocation untouched; 0 sets no bound.
	MaxInvocationRowID int64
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

const prunePage = 500

// PruneResponses drops the response text (ResponseKeys) from the metadata of
// invocations and desires recorded before opts.Before. Each touched row keeps
// everything else and gains <key>_bytes, the size of what was dropped (unless
// the row already records it), and response_pruned, the time of the prune.
// Rows are rewritten one short transaction per page, so a running hook waits
// for at most one page.
func (s *SQLiteStore) PruneResponses(ctx context.Context, opts PruneOptions) (PruneResult, error) {
	var res PruneResult
	if opts.Before.IsZero() {
		return res, fmt.Errorf("prune: no cutoff time")
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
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
WHERE rowid > ? AND (? <= 0 OR rowid <= ?) AND substr(timestamp, 1, 19) <= ?
  AND metadata IS NOT NULL AND json_valid(metadata) AND (` + strings.Join(has, " OR ") + `)
ORDER BY rowid LIMIT ?`
	pruned := opts.Now.UTC().Format(time.RFC3339)
	var after int64
	touched := 0
	for {
		rows, err := s.db.QueryContext(ctx, q, after, maxRowID, maxRowID, second, prunePage)
		if err != nil {
			return touched, fmt.Errorf("prune %s: %w", table, err)
		}
		var page []prunedRow
		n := 0
		for rows.Next() {
			var rowid int64
			var ts, meta string
			if err := rows.Scan(&rowid, &ts, &meta); err != nil {
				rows.Close()
				return touched, fmt.Errorf("prune %s: %w", table, err)
			}
			n++
			after = rowid
			at, err := time.Parse(time.RFC3339Nano, ts)
			if err != nil || !at.Before(before) {
				continue
			}
			out, dropped, ok := dropResponses([]byte(meta), pruned)
			if !ok {
				continue
			}
			res.MetadataBytesBefore += int64(len(meta))
			res.MetadataBytesAfter += int64(len(out))
			res.ResponseBytes += dropped
			page = append(page, prunedRow{rowid, out})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return touched, fmt.Errorf("prune %s: %w", table, err)
		}
		if len(page) > 0 && !opts.DryRun {
			if err := s.writePrunePage(ctx, table, page); err != nil {
				return touched, err
			}
		}
		touched += len(page)
		if n < prunePage {
			return touched, nil
		}
	}
}

type prunedRow struct {
	rowid int64
	meta  []byte
}

func (s *SQLiteStore) writePrunePage(ctx context.Context, table string, page []prunedRow) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("prune %s: %w", table, err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	stmt, err := tx.PrepareContext(ctx, `UPDATE `+table+` SET metadata = ? WHERE rowid = ?`)
	if err != nil {
		return fmt.Errorf("prune %s: %w", table, err)
	}
	defer stmt.Close()
	for _, r := range page {
		if _, err := stmt.ExecContext(ctx, string(r.meta), r.rowid); err != nil {
			return fmt.Errorf("prune %s: %w", table, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("prune %s: %w", table, err)
	}
	return nil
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
// lock while it runs.
func (s *SQLiteStore) Vacuum(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("vacuum: %w", err)
	}
	return nil
}
