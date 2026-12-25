package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ReadRow is one successful candidate Quipu read, as entity-use needs it.
type ReadRow struct {
	ID         string
	InstanceID string
	ToolName   string
	Metadata   []byte
}

// readPage keeps each read transaction short: a live hook writer waits at
// most for one page, never for the whole scan.
const readPage = 500

// ScanReads calls fn for every successful invocation that is a candidate
// Quipu read: a tool whose name names Quipu, or a shell call whose parsed
// programs include sd, st-context, cy or curl. Rows come in rowid order, one
// short query per page.
//
// A non-zero until keeps only rows recorded before it.
func (s *SQLiteStore) ScanReads(ctx context.Context, until time.Time, fn func(ReadRow) error) error {
	const q = `SELECT rowid, id, COALESCE(instance_id, ''), tool_name, COALESCE(metadata, '')
FROM invocations
WHERE rowid > ? AND is_error = 0 AND (? = '' OR timestamp < ?) AND (
  (tool_name LIKE 'mcp%' AND lower(tool_name) LIKE '%quipu%')
  OR (json_valid(metadata) AND EXISTS (
    SELECT 1 FROM json_each(metadata, '$.command_argv0')
    WHERE value IN ('sd', 'st-context', 'cy', 'curl'))))
ORDER BY rowid LIMIT ?`
	var after int64
	var before string
	if !until.IsZero() {
		before = until.UTC().Format(time.RFC3339Nano)
	}
	for {
		rows, err := s.db.QueryContext(ctx, q, after, before, before, readPage)
		if err != nil {
			return fmt.Errorf("scan reads: %w", err)
		}
		var page []ReadRow
		for rows.Next() {
			var r ReadRow
			var meta sql.NullString
			if err := rows.Scan(&after, &r.ID, &r.InstanceID, &r.ToolName, &meta); err != nil {
				rows.Close()
				return fmt.Errorf("scan reads: %w", err)
			}
			r.Metadata = []byte(meta.String)
			page = append(page, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return fmt.Errorf("scan reads: %w", err)
		}
		for _, r := range page {
			if err := fn(r); err != nil {
				return err
			}
		}
		if len(page) < readPage {
			return nil
		}
	}
}
