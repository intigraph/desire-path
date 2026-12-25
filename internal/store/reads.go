package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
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
// read: a tool whose lowercased name matches one of toolGlobs (SQLite GLOB),
// or a shell call whose parsed programs include one of programs. The caller
// applies the exact classifier; this is only a prefilter. Rows come in rowid
// order, one short query per page. With no globs and no programs nothing is
// a candidate.
//
// A non-zero until keeps only rows recorded before it, compared as times.
func (s *SQLiteStore) ScanReads(ctx context.Context, until time.Time, toolGlobs, programs []string, fn func(ReadRow) error) error {
	var match []string
	var args []any
	for _, g := range toolGlobs {
		match = append(match, "lower(tool_name) GLOB ?")
		args = append(args, g)
	}
	if len(programs) > 0 {
		match = append(match, `(json_valid(metadata) AND EXISTS (
    SELECT 1 FROM json_each(metadata, '$.command_argv0')
    WHERE value IN (?`+strings.Repeat(", ?", len(programs)-1)+`)))`)
		for _, p := range programs {
			args = append(args, p)
		}
	}
	if len(match) == 0 {
		return nil
	}
	// Stored timestamps are UTC RFC 3339 with a variable fraction, so string
	// order is not time order within a second. The prefilter compares whole
	// seconds; each row's time is then compared exactly.
	var second string
	if !until.IsZero() {
		until = until.UTC()
		second = until.Format("2006-01-02T15:04:05")
	}
	q := `SELECT rowid, id, COALESCE(instance_id, ''), tool_name, timestamp, COALESCE(metadata, '')
FROM invocations
WHERE rowid > ? AND is_error = 0 AND (? = '' OR substr(timestamp, 1, 19) <= ?) AND (` + strings.Join(match, " OR ") + `)
ORDER BY rowid LIMIT ?`
	var after int64
	for {
		qargs := append([]any{after, second, second}, args...)
		qargs = append(qargs, readPage)
		rows, err := s.db.QueryContext(ctx, q, qargs...)
		if err != nil {
			return fmt.Errorf("scan reads: %w", err)
		}
		var page []ReadRow
		n := 0
		for rows.Next() {
			var r ReadRow
			var ts string
			var meta sql.NullString
			if err := rows.Scan(&after, &r.ID, &r.InstanceID, &r.ToolName, &ts, &meta); err != nil {
				rows.Close()
				return fmt.Errorf("scan reads: %w", err)
			}
			n++
			if !until.IsZero() {
				at, err := time.Parse(time.RFC3339Nano, ts)
				if err != nil || !at.Before(until) {
					continue
				}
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
		if n < readPage {
			return nil
		}
	}
}
