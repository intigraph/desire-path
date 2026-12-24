// Package store provides SQLite-backed persistence for desire-path data.
package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/scbrown/desire-path/internal/model"

	_ "modernc.org/sqlite"
)

const schemaVersion = 8

// SQLiteStore implements Store using a local SQLite database.
type SQLiteStore struct {
	db *sql.DB
}

// New opens (or creates) a SQLite database at dbPath.
// It auto-creates the parent directory (e.g. ~/.dp/) and runs
// schema migrations to ensure the database is up to date.
func New(dbPath string) (*SQLiteStore, error) {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir %s: %w", dir, err)
	}

	// Hooks of parallel agents write at the same time, so wait for the lock
	// instead of losing the record. The driver reads settings only from _pragma.
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	// Single connection: one process writes one record at a time.
	db.SetMaxOpenConns(1)

	s := &SQLiteStore{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// NewReadOnly opens an existing current-schema database without migrations.
// SQLite mode=ro enforces the boundary even if a caller attempts a write.
func NewReadOnly(dbPath string) (*SQLiteStore, error) {
	path, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, fmt.Errorf("resolve read-only database: %w", err)
	}
	u := url.URL{Scheme: "file", Path: path}
	query := url.Values{"mode": {"ro"}, "_pragma": {"busy_timeout(5000)"}}
	u.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open read-only database: %w", err)
	}
	db.SetMaxOpenConns(1)
	var version int
	if err := db.QueryRow("SELECT version FROM schema_version LIMIT 1").Scan(&version); err != nil {
		db.Close()
		return nil, fmt.Errorf("read existing database schema: %w", err)
	}
	if version != schemaVersion {
		db.Close()
		return nil, fmt.Errorf("read-only database schema %d, expected %d; report cannot migrate", version, schemaVersion)
	}
	return &SQLiteStore{db: db}, nil
}

// migrate runs schema migrations up to the current version.
func (s *SQLiteStore) migrate() error {
	// Create version table if it doesn't exist.
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER NOT NULL
	)`); err != nil {
		return fmt.Errorf("create version table: %w", err)
	}

	var ver int
	err := s.db.QueryRow("SELECT version FROM schema_version LIMIT 1").Scan(&ver)
	if err == sql.ErrNoRows {
		ver = 0
	} else if err != nil {
		return fmt.Errorf("read version: %w", err)
	}

	if ver < 1 {
		if err := s.migrateV1(); err != nil {
			return err
		}
	}

	if ver < 2 {
		if err := s.migrateV2(); err != nil {
			return err
		}
	}

	if ver < 3 {
		if err := s.migrateV3(); err != nil {
			return err
		}
	}

	if ver < 4 {
		if err := s.migrateV4(); err != nil {
			return err
		}
	}

	if ver < 5 {
		if err := s.migrateV5(); err != nil {
			return err
		}
	}

	if ver < 6 {
		if err := s.migrateV6(); err != nil {
			return err
		}
	}

	if ver < 7 {
		if err := s.migrateV7(); err != nil {
			return err
		}
	}

	if ver < 8 {
		if err := s.migrateV8(); err != nil {
			return err
		}
	}

	// Not a schema version: older releases refuse a version they do not know, and
	// this changes no data. A failure here only leaves the lookup slower.
	_, _ = s.db.Exec(failureSessionIndexSQL)

	return nil
}

func (s *SQLiteStore) migrateV1() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS desires (
			id         TEXT PRIMARY KEY,
			tool_name  TEXT NOT NULL,
			tool_input TEXT,
			error      TEXT NOT NULL,
			source     TEXT,
			session_id TEXT,
			cwd        TEXT,
			timestamp  TEXT NOT NULL,
			metadata   TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_desires_tool_name ON desires(tool_name)`,
		`CREATE INDEX IF NOT EXISTS idx_desires_source ON desires(source)`,
		`CREATE INDEX IF NOT EXISTS idx_desires_timestamp ON desires(timestamp)`,
		`CREATE TABLE IF NOT EXISTS aliases (
			from_name  TEXT PRIMARY KEY,
			to_name    TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`INSERT OR REPLACE INTO schema_version (version) VALUES (1)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v1: %w", err)
		}
	}
	return nil
}

func (s *SQLiteStore) migrateV2() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS invocations (
			id          TEXT PRIMARY KEY,
			source      TEXT NOT NULL,
			instance_id TEXT,
			host_id     TEXT,
			tool_name   TEXT NOT NULL,
			is_error    INTEGER NOT NULL DEFAULT 0,
			error       TEXT,
			cwd         TEXT,
			timestamp   TEXT NOT NULL,
			metadata    TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_invocations_source ON invocations(source)`,
		`CREATE INDEX IF NOT EXISTS idx_invocations_instance_id ON invocations(instance_id)`,
		`CREATE INDEX IF NOT EXISTS idx_invocations_tool_name ON invocations(tool_name)`,
		`CREATE INDEX IF NOT EXISTS idx_invocations_timestamp ON invocations(timestamp)`,
		`CREATE INDEX IF NOT EXISTS idx_invocations_is_error ON invocations(is_error)`,
		`UPDATE schema_version SET version = 2`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v2: %w", err)
		}
	}
	return nil
}

func (s *SQLiteStore) migrateV3() error {
	stmts := []string{
		// Recreate aliases table with composite PK and new columns.
		`CREATE TABLE IF NOT EXISTS aliases_v3 (
			from_name  TEXT NOT NULL,
			to_name    TEXT NOT NULL,
			tool       TEXT NOT NULL DEFAULT '',
			param      TEXT NOT NULL DEFAULT '',
			command    TEXT NOT NULL DEFAULT '',
			match_kind TEXT NOT NULL DEFAULT '',
			message    TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			PRIMARY KEY (from_name, tool, param, command, match_kind)
		)`,
		`INSERT OR IGNORE INTO aliases_v3 (from_name, to_name, tool, param, command, match_kind, message, created_at)
			SELECT from_name, to_name, '', '', '', '', '', created_at FROM aliases`,
		`DROP TABLE aliases`,
		`ALTER TABLE aliases_v3 RENAME TO aliases`,
		`CREATE INDEX IF NOT EXISTS idx_aliases_tool_command ON aliases(tool, command)`,
		`UPDATE schema_version SET version = 3`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v3: %w", err)
		}
	}
	return nil
}

func (s *SQLiteStore) migrateV4() error {
	stmts := []string{
		`ALTER TABLE desires ADD COLUMN category TEXT`,
		`CREATE INDEX IF NOT EXISTS idx_desires_category ON desires(category)`,
		`UPDATE schema_version SET version = 4`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v4: %w", err)
		}
	}
	return nil
}

func (s *SQLiteStore) migrateV5() error {
	stmts := []string{
		`ALTER TABLE invocations ADD COLUMN turn_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE invocations ADD COLUMN turn_sequence INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE invocations ADD COLUMN turn_length INTEGER NOT NULL DEFAULT 0`,
		`CREATE INDEX IF NOT EXISTS idx_invocations_turn_id ON invocations(turn_id)`,
		`CREATE INDEX IF NOT EXISTS idx_invocations_turn_length ON invocations(turn_length)`,
		`UPDATE schema_version SET version = 5`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v5: %w", err)
		}
	}
	return nil
}

func (s *SQLiteStore) migrateV6() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS recoveries (
			id         TEXT PRIMARY KEY,
			tool_name  TEXT NOT NULL,
			desire_id  TEXT,
			timestamp  TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_recoveries_tool_name ON recoveries(tool_name)`,
		`CREATE INDEX IF NOT EXISTS idx_recoveries_timestamp ON recoveries(timestamp)`,
		`UPDATE schema_version SET version = 6`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v6: %w", err)
		}
	}
	return nil
}

// migrateV8 keeps the recovering call's input next to the failure it
// recovered, so argument-value corrections can be counted.
func (s *SQLiteStore) migrateV8() error {
	stmts := []string{
		`ALTER TABLE recoveries ADD COLUMN tool_input TEXT`,
		`ALTER TABLE recoveries ADD COLUMN changed_keys TEXT`,
		`ALTER TABLE recoveries ADD COLUMN category TEXT`,
		`CREATE INDEX IF NOT EXISTS idx_recoveries_category ON recoveries(category)`,
		`UPDATE schema_version SET version = 8`,
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin v8 migration: %w", err)
	}
	defer tx.Rollback()
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v8: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit v8 migration: %w", err)
	}
	return nil
}

// failureSessionIndexSQL covers the session and time of precedingFailureSQL.
const failureSessionIndexSQL = `CREATE INDEX IF NOT EXISTS idx_desires_session_time
   ON desires(coalesce(session_id, ''), timestamp)`

// precedingFailureSQL finds the newest matching failure in a time window. It starts
// from the session index, so it reads only this session's failures in the window and
// not those of every other session. The first bound is a whole second, a prefix of
// any stored time it admits; the exact bounds follow. "+" keeps SQLite off the
// tool_name index, which holds every failure of a common tool.
const precedingFailureSQL = `SELECT id, tool_input FROM desires
   WHERE timestamp >= ? AND +tool_name = ? AND coalesce(source, '') = ? AND coalesce(session_id, '') = ?
     AND rtrim(timestamp, 'Z') > ? AND rtrim(timestamp, 'Z') < ?
   ORDER BY rtrim(timestamp, 'Z') DESC, rowid DESC LIMIT 1`

// DetectAndRecordRecovery checks if a successful invocation represents a recovery
// from a previous failure pattern. If the tool had recent desires (failures) but
// this invocation succeeded, record a recovery event.
//
// The recovery keeps inv.ToolInput as given (the same input a failed call's
// desire keeps) and the keys whose values differ from the failed call. When
// both inputs are objects with the same keys and only values changed, the
// recovery and an uncategorized failed desire are categorized wrong-argument.
func (s *SQLiteStore) DetectAndRecordRecovery(ctx context.Context, inv model.Invocation) error {
	if inv.IsError {
		return nil // Only successes can be recoveries
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin recovery: %w", err)
	}
	defer tx.Rollback()

	// Stored timestamps are UTC RFC3339Nano. Strip Z so a whole second
	// sorts before its fractional successors, preserving nanosecond precision.
	end := inv.Timestamp.UTC()
	start := end.Add(-7 * 24 * time.Hour)
	const layout = "2006-01-02T15:04:05.999999999"
	var desireID string
	var failedInput sql.NullString
	err = tx.QueryRowContext(ctx, precedingFailureSQL,
		start.Format("2006-01-02T15:04:05"), inv.ToolName, inv.Source, inv.InstanceID, start.Format(layout), end.Format(layout),
	).Scan(&desireID, &failedInput)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find preceding failure: %w", err)
	}

	changed, valuesOnly := ArgumentDiff(json.RawMessage(failedInput.String), inv.ToolInput)
	var category, changedKeys, toolInput any
	if valuesOnly {
		category = model.CategoryWrongArgument
	}
	if changed != nil {
		b, _ := json.Marshal(changed) // []string cannot fail
		changedKeys = string(b)
	}
	if len(inv.ToolInput) > 0 {
		toolInput = string(inv.ToolInput)
	}

	id := inv.ID + "-recovery"
	result, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO recoveries (id, tool_name, desire_id, timestamp, tool_input, changed_keys, category)
 SELECT ?, ?, ?, ?, ?, ?, ?
 WHERE NOT EXISTS (SELECT 1 FROM recoveries WHERE tool_name = ? AND desire_id = ?)`,
		id, inv.ToolName, desireID, inv.Timestamp.UTC().Format(time.RFC3339Nano), toolInput, changedKeys, category, inv.ToolName, desireID,
	)
	if err != nil {
		return fmt.Errorf("insert recovery: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check recovery insert: %w", err)
	}
	if inserted > 0 && valuesOnly {
		// Never overwrite a category the failure was already given.
		if _, err := tx.ExecContext(ctx,
			`UPDATE desires SET category = ? WHERE id = ? AND (category IS NULL OR category = '')`,
			model.CategoryWrongArgument, desireID,
		); err != nil {
			return fmt.Errorf("categorize recovered desire: %w", err)
		}
	}
	return tx.Commit()
}

// ArgumentDiff compares a failed call's input with the input of the call that
// recovered it. changed lists, sorted, every top-level key whose value differs
// or that is present in only one input; it is nil when either input is not a
// JSON object. valuesOnly reports that both are objects with the same key set
// and at least one value differs: the wrong-argument case.
func ArgumentDiff(failed, recovered json.RawMessage) (changed []string, valuesOnly bool) {
	var a, b map[string]json.RawMessage
	if json.Unmarshal(failed, &a) != nil || json.Unmarshal(recovered, &b) != nil || a == nil || b == nil {
		return nil, false
	}
	changed = []string{}
	sameKeys := len(a) == len(b)
	for k, av := range a {
		bv, ok := b[k]
		if !ok {
			sameKeys = false
			changed = append(changed, k)
			continue
		}
		if !jsonEqual(av, bv) {
			changed = append(changed, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			sameKeys = false
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	return changed, sameKeys && len(changed) > 0
}

// jsonEqual compares two JSON values semantically (whitespace and object key
// order do not matter).
func jsonEqual(a, b json.RawMessage) bool {
	decode := func(raw json.RawMessage) any {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var value any
		if err := dec.Decode(&value); err != nil {
			return raw
		} // Already validated by ArgumentDiff.
		return normalizeNumbers(value)
	}
	return reflect.DeepEqual(decode(a), decode(b))
}

// normalizeNumbers gives equivalent decimal spellings the same coefficient
// and exponent without rounding IDs or expanding large powers of ten.
func normalizeNumbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		mantissa, exponent, ok := strings.Cut(strings.ToLower(v.String()), "e")
		var power big.Int
		if ok {
			power.SetString(exponent, 10)
		} // Valid JSON exponent.
		mantissa, negative := strings.CutPrefix(mantissa, "-")
		whole, fraction, _ := strings.Cut(mantissa, ".")
		digits := strings.TrimLeft(whole+fraction, "0")
		if digits == "" {
			return json.Number("0")
		}
		coeff := strings.TrimRight(digits, "0")
		power.Add(&power, big.NewInt(int64(len(digits)-len(coeff)-len(fraction))))
		if negative {
			coeff = "-" + coeff
		}
		return json.Number(coeff + "e" + power.String())
	case []any:
		for i, x := range v {
			v[i] = normalizeNumbers(x)
		}
	case map[string]any:
		for k, x := range v {
			v[k] = normalizeNumbers(x)
		}
	}
	return value
}

// ListRecoveries returns recovery events matching the filter options.
func (s *SQLiteStore) ListRecoveries(ctx context.Context, since time.Time, limit int) ([]model.Recovery, error) {
	query := "SELECT id, tool_name, desire_id, timestamp, tool_input, changed_keys, category FROM recoveries WHERE 1=1"
	var args []any
	if !since.IsZero() {
		query += " AND timestamp >= ?"
		args = append(args, since.UTC().Format(time.RFC3339Nano))
	}
	query += " ORDER BY timestamp DESC"
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query recoveries: %w", err)
	}
	defer rows.Close()

	var results []model.Recovery
	for rows.Next() {
		var r model.Recovery
		var ts string
		var desireID, toolInput, changedKeys, category sql.NullString
		if err := rows.Scan(&r.ID, &r.ToolName, &desireID, &ts, &toolInput, &changedKeys, &category); err != nil {
			return nil, fmt.Errorf("scan recovery: %w", err)
		}
		r.DesireID = desireID.String
		r.Timestamp, _ = time.Parse(time.RFC3339Nano, ts)
		if toolInput.Valid && toolInput.String != "" {
			r.ToolInput = json.RawMessage(toolInput.String)
		}
		if changedKeys.Valid && changedKeys.String != "" {
			_ = json.Unmarshal([]byte(changedKeys.String), &r.ChangedKeys)
		}
		r.Category = category.String
		results = append(results, r)
	}
	return results, rows.Err()
}

// RecoveryStats returns counts of recoveries per tool.
func (s *SQLiteStore) RecoveryStats(ctx context.Context) ([]model.RecoveryStat, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT tool_name, COUNT(*) as count, MAX(timestamp) as last_recovery
		FROM recoveries GROUP BY tool_name ORDER BY count DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("query recovery stats: %w", err)
	}
	defer rows.Close()

	var results []model.RecoveryStat
	for rows.Next() {
		var r model.RecoveryStat
		var ts string
		if err := rows.Scan(&r.ToolName, &r.Count, &ts); err != nil {
			return nil, fmt.Errorf("scan recovery stat: %w", err)
		}
		r.LastRecovery, _ = time.Parse(time.RFC3339Nano, ts)
		results = append(results, r)
	}
	return results, rows.Err()
}

// RecordDesire persists a single failed tool call.
func (s *SQLiteStore) RecordDesire(ctx context.Context, d model.Desire) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO desires (id, tool_name, tool_input, error, category, source, session_id, cwd, timestamp, metadata)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID,
		d.ToolName,
		nullableJSON(d.ToolInput),
		d.Error,
		nullableString(d.Category),
		nullableString(d.Source),
		nullableString(d.SessionID),
		nullableString(d.CWD),
		d.Timestamp.UTC().Format(time.RFC3339Nano),
		nullableJSON(d.Metadata),
	)
	if err != nil {
		return fmt.Errorf("insert desire: %w", err)
	}
	return nil
}

// ListDesires returns desires matching the given filter options.
func (s *SQLiteStore) ListDesires(ctx context.Context, opts ListOpts) ([]model.Desire, error) {
	query := "SELECT id, tool_name, tool_input, error, category, source, session_id, cwd, timestamp, metadata FROM desires WHERE 1=1"
	var args []any

	if !opts.Since.IsZero() {
		query += " AND timestamp >= ?"
		args = append(args, opts.Since.UTC().Format(time.RFC3339Nano))
	}
	if opts.Source != "" {
		query += " AND source = ?"
		args = append(args, opts.Source)
	}
	if opts.ToolName != "" {
		query += " AND tool_name = ?"
		args = append(args, opts.ToolName)
	}
	if opts.Category != "" {
		query += " AND category = ?"
		args = append(args, opts.Category)
	}
	query += " ORDER BY timestamp DESC"
	if opts.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", opts.Limit)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list desires: %w", err)
	}
	defer rows.Close()

	var desires []model.Desire
	for rows.Next() {
		var d model.Desire
		var toolInput, category, source, sessionID, cwd, ts, metadata sql.NullString
		if err := rows.Scan(&d.ID, &d.ToolName, &toolInput, &d.Error, &category, &source, &sessionID, &cwd, &ts, &metadata); err != nil {
			return nil, fmt.Errorf("scan desire: %w", err)
		}
		d.Category = category.String
		d.Source = source.String
		d.SessionID = sessionID.String
		d.CWD = cwd.String
		if toolInput.Valid && toolInput.String != "" {
			d.ToolInput = []byte(toolInput.String)
		}
		if metadata.Valid && metadata.String != "" {
			d.Metadata = []byte(metadata.String)
		}
		t, err := time.Parse(time.RFC3339Nano, ts.String)
		if err != nil {
			return nil, fmt.Errorf("parse timestamp %q: %w", ts.String, err)
		}
		d.Timestamp = t
		desires = append(desires, d)
	}
	return desires, rows.Err()
}

// GetPaths returns aggregated desire patterns ranked by frequency.
func (s *SQLiteStore) GetPaths(ctx context.Context, opts PathOpts) ([]model.Path, error) {
	query := `SELECT
		d.tool_name,
		COUNT(*) as cnt,
		MIN(d.timestamp) as first_seen,
		MAX(d.timestamp) as last_seen,
		a.to_name
	FROM desires d
	LEFT JOIN aliases a ON a.from_name = d.tool_name AND a.tool = '' AND a.param = ''`

	var args []any
	if !opts.Since.IsZero() {
		query += " WHERE d.timestamp >= ?"
		args = append(args, opts.Since.UTC().Format(time.RFC3339Nano))
	}
	query += " GROUP BY d.tool_name ORDER BY cnt DESC"
	if opts.Top > 0 {
		query += fmt.Sprintf(" LIMIT %d", opts.Top)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("get paths: %w", err)
	}
	defer rows.Close()

	var paths []model.Path
	for rows.Next() {
		var p model.Path
		var firstSeen, lastSeen string
		var aliasTo sql.NullString
		if err := rows.Scan(&p.Pattern, &p.Count, &firstSeen, &lastSeen, &aliasTo); err != nil {
			return nil, fmt.Errorf("scan path: %w", err)
		}
		p.ID = p.Pattern // Use tool_name as ID for aggregated paths.
		p.FirstSeen, _ = time.Parse(time.RFC3339Nano, firstSeen)
		p.LastSeen, _ = time.Parse(time.RFC3339Nano, lastSeen)
		if aliasTo.Valid {
			p.AliasTo = aliasTo.String
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

// SetAlias creates or updates an alias or parameter correction rule.
func (s *SQLiteStore) SetAlias(ctx context.Context, a model.Alias) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO aliases (from_name, to_name, tool, param, command, match_kind, message, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.From, a.To, a.Tool, a.Param, a.Command, a.MatchKind, a.Message,
		time.Now().UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return fmt.Errorf("set alias: %w", err)
	}
	return nil
}

// GetAlias returns a single alias by its composite key, or nil if not found.
func (s *SQLiteStore) GetAlias(ctx context.Context, from, tool, param, command, matchKind string) (*model.Alias, error) {
	var a model.Alias
	var createdAt string
	err := s.db.QueryRowContext(ctx,
		`SELECT from_name, to_name, tool, param, command, match_kind, message, created_at
		 FROM aliases WHERE from_name = ? AND tool = ? AND param = ? AND command = ? AND match_kind = ?`,
		from, tool, param, command, matchKind,
	).Scan(&a.From, &a.To, &a.Tool, &a.Param, &a.Command, &a.MatchKind, &a.Message, &createdAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get alias: %w", err)
	}
	a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	return &a, nil
}

// GetAliases returns all configured aliases and parameter correction rules.
func (s *SQLiteStore) GetAliases(ctx context.Context) ([]model.Alias, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT from_name, to_name, tool, param, command, match_kind, message, created_at
		 FROM aliases ORDER BY tool, command, param, from_name`)
	if err != nil {
		return nil, fmt.Errorf("get aliases: %w", err)
	}
	defer rows.Close()

	var aliases []model.Alias
	for rows.Next() {
		var a model.Alias
		var createdAt string
		if err := rows.Scan(&a.From, &a.To, &a.Tool, &a.Param, &a.Command, &a.MatchKind, &a.Message, &createdAt); err != nil {
			return nil, fmt.Errorf("scan alias: %w", err)
		}
		a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		aliases = append(aliases, a)
	}
	return aliases, rows.Err()
}

// DeleteAlias removes an alias by its composite key. Returns true if deleted.
func (s *SQLiteStore) DeleteAlias(ctx context.Context, from, tool, param, command, matchKind string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM aliases WHERE from_name = ? AND tool = ? AND param = ? AND command = ? AND match_kind = ?`,
		from, tool, param, command, matchKind)
	if err != nil {
		return false, fmt.Errorf("delete alias: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("rows affected: %w", err)
	}
	return n > 0, nil
}

// GetRulesForTool returns all parameter correction rules for a specific tool.
func (s *SQLiteStore) GetRulesForTool(ctx context.Context, tool string) ([]model.Alias, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT from_name, to_name, tool, param, command, match_kind, message, created_at
		 FROM aliases WHERE tool = ? ORDER BY command, param, from_name`, tool)
	if err != nil {
		return nil, fmt.Errorf("get rules for tool: %w", err)
	}
	defer rows.Close()

	var rules []model.Alias
	for rows.Next() {
		var a model.Alias
		var createdAt string
		if err := rows.Scan(&a.From, &a.To, &a.Tool, &a.Param, &a.Command, &a.MatchKind, &a.Message, &createdAt); err != nil {
			return nil, fmt.Errorf("scan rule: %w", err)
		}
		a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		rules = append(rules, a)
	}
	return rules, rows.Err()
}

// Stats returns summary statistics about stored desires.
func (s *SQLiteStore) Stats(ctx context.Context) (Stats, error) {
	var st Stats

	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM desires").Scan(&st.TotalDesires); err != nil {
		return st, fmt.Errorf("count desires: %w", err)
	}

	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT tool_name) FROM desires").Scan(&st.UniquePaths); err != nil {
		return st, fmt.Errorf("count unique paths: %w", err)
	}

	// Top sources (top 5).
	srcRows, err := s.db.QueryContext(ctx,
		"SELECT source, COUNT(*) FROM desires WHERE source IS NOT NULL AND source != '' GROUP BY source ORDER BY COUNT(*) DESC LIMIT 5")
	if err != nil {
		return st, fmt.Errorf("count sources: %w", err)
	}
	defer srcRows.Close()

	st.TopSources = make(map[string]int)
	for srcRows.Next() {
		var source string
		var count int
		if err := srcRows.Scan(&source, &count); err != nil {
			return st, fmt.Errorf("scan source: %w", err)
		}
		st.TopSources[source] = count
	}
	if err := srcRows.Err(); err != nil {
		return st, err
	}

	// Top 5 most common desires (tool names).
	toolRows, err := s.db.QueryContext(ctx,
		"SELECT tool_name, COUNT(*) as cnt FROM desires GROUP BY tool_name ORDER BY cnt DESC LIMIT 5")
	if err != nil {
		return st, fmt.Errorf("top desires: %w", err)
	}
	defer toolRows.Close()

	for toolRows.Next() {
		var nc NameCount
		if err := toolRows.Scan(&nc.Name, &nc.Count); err != nil {
			return st, fmt.Errorf("scan top desire: %w", err)
		}
		st.TopDesires = append(st.TopDesires, nc)
	}
	if err := toolRows.Err(); err != nil {
		return st, err
	}

	// Date range.
	if st.TotalDesires > 0 {
		var earliest, latest string
		if err := s.db.QueryRowContext(ctx,
			"SELECT MIN(timestamp), MAX(timestamp) FROM desires").Scan(&earliest, &latest); err != nil {
			return st, fmt.Errorf("date range: %w", err)
		}
		st.Earliest, _ = time.Parse(time.RFC3339Nano, earliest)
		st.Latest, _ = time.Parse(time.RFC3339Nano, latest)
	}

	// Time-window counts.
	now := time.Now().UTC()
	for _, w := range []struct {
		dur time.Duration
		dst *int
	}{
		{24 * time.Hour, &st.Last24h},
		{7 * 24 * time.Hour, &st.Last7d},
		{30 * 24 * time.Hour, &st.Last30d},
	} {
		since := now.Add(-w.dur).Format(time.RFC3339Nano)
		if err := s.db.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM desires WHERE timestamp >= ?", since).Scan(w.dst); err != nil {
			return st, fmt.Errorf("count since %v: %w", w.dur, err)
		}
	}

	return st, nil
}

// InspectPath returns detailed inspection data for a specific tool name pattern.
func (s *SQLiteStore) InspectPath(ctx context.Context, opts InspectOpts) (*InspectResult, error) {
	topN := opts.TopN
	if topN <= 0 {
		topN = 5
	}

	// Determine whether to use exact match or LIKE.
	// Only % triggers LIKE mode; underscores are common in tool names.
	hasWildcard := strings.Contains(opts.Pattern, "%")
	matchClause := "tool_name = ?"
	if hasWildcard {
		matchClause = "tool_name LIKE ?"
	}

	// Build WHERE clause with optional Since filter.
	where := "WHERE " + matchClause
	args := []any{opts.Pattern}
	if !opts.Since.IsZero() {
		where += " AND timestamp >= ?"
		args = append(args, opts.Since.UTC().Format(time.RFC3339Nano))
	}

	// Summary: total count, first/last seen.
	var result InspectResult
	result.Pattern = opts.Pattern

	var firstSeen, lastSeen sql.NullString
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*), MIN(timestamp), MAX(timestamp) FROM desires "+where, args...,
	).Scan(&result.Total, &firstSeen, &lastSeen)
	if err != nil {
		return nil, fmt.Errorf("inspect summary: %w", err)
	}

	if result.Total == 0 {
		return &result, nil
	}

	if firstSeen.Valid {
		result.FirstSeen, _ = time.Parse(time.RFC3339Nano, firstSeen.String)
	}
	if lastSeen.Valid {
		result.LastSeen, _ = time.Parse(time.RFC3339Nano, lastSeen.String)
	}

	// Check for alias (only meaningful for exact match).
	if !hasWildcard {
		var aliasTo sql.NullString
		_ = s.db.QueryRowContext(ctx,
			"SELECT to_name FROM aliases WHERE from_name = ? AND tool = '' AND param = ''", opts.Pattern,
		).Scan(&aliasTo)
		if aliasTo.Valid {
			result.AliasTo = aliasTo.String
		}
	}

	// Histogram: count by date.
	histRows, err := s.db.QueryContext(ctx,
		"SELECT substr(timestamp, 1, 10) AS day, COUNT(*) AS cnt FROM desires "+
			where+" GROUP BY day ORDER BY day", args...)
	if err != nil {
		return nil, fmt.Errorf("inspect histogram: %w", err)
	}
	defer histRows.Close()

	for histRows.Next() {
		var dc DateCount
		if err := histRows.Scan(&dc.Date, &dc.Count); err != nil {
			return nil, fmt.Errorf("scan histogram: %w", err)
		}
		result.Histogram = append(result.Histogram, dc)
	}
	if err := histRows.Err(); err != nil {
		return nil, err
	}

	// Top tool_input values.
	inputRows, err := s.db.QueryContext(ctx,
		fmt.Sprintf("SELECT tool_input, COUNT(*) AS cnt FROM desires %s AND tool_input IS NOT NULL AND tool_input != '' GROUP BY tool_input ORDER BY cnt DESC LIMIT %d", where, topN),
		args...)
	if err != nil {
		return nil, fmt.Errorf("inspect top inputs: %w", err)
	}
	defer inputRows.Close()

	for inputRows.Next() {
		var nc NameCount
		if err := inputRows.Scan(&nc.Name, &nc.Count); err != nil {
			return nil, fmt.Errorf("scan top input: %w", err)
		}
		result.TopInputs = append(result.TopInputs, nc)
	}
	if err := inputRows.Err(); err != nil {
		return nil, err
	}

	// Top error messages.
	errRows, err := s.db.QueryContext(ctx,
		fmt.Sprintf("SELECT error, COUNT(*) AS cnt FROM desires %s AND error != '' GROUP BY error ORDER BY cnt DESC LIMIT %d", where, topN),
		args...)
	if err != nil {
		return nil, fmt.Errorf("inspect top errors: %w", err)
	}
	defer errRows.Close()

	for errRows.Next() {
		var nc NameCount
		if err := errRows.Scan(&nc.Name, &nc.Count); err != nil {
			return nil, fmt.Errorf("scan top error: %w", err)
		}
		result.TopErrors = append(result.TopErrors, nc)
	}
	if err := errRows.Err(); err != nil {
		return nil, err
	}

	return &result, nil
}

// RecordInvocation persists a single tool invocation.
func (s *SQLiteStore) RecordInvocation(ctx context.Context, inv model.Invocation) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO invocations (id, source, instance_id, host_id, tool_name, is_error, error, cwd, timestamp, metadata, turn_id, turn_sequence, turn_length)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inv.ID,
		inv.Source,
		nullableString(inv.InstanceID),
		nullableString(inv.HostID),
		inv.ToolName,
		boolToInt(inv.IsError),
		nullableString(inv.Error),
		nullableString(inv.CWD),
		inv.Timestamp.UTC().Format(time.RFC3339Nano),
		nullableJSON(inv.Metadata),
		inv.TurnID,
		inv.TurnSequence,
		inv.TurnLength,
	)
	if err != nil {
		return fmt.Errorf("insert invocation: %w", err)
	}
	return nil
}

// FillTurn adds turn fields to a stored invocation that has none. A row that
// already has a turn is left alone.
func (s *SQLiteStore) FillTurn(ctx context.Context, id, turnID string, sequence, length int) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE invocations SET turn_id = ?, turn_sequence = ?, turn_length = ? WHERE id = ? AND turn_id = ''`,
		turnID, sequence, length, id)
	if err != nil {
		return fmt.Errorf("fill turn: %w", err)
	}
	return nil
}

// ListInvocations returns invocations matching the given filter options.
func (s *SQLiteStore) ListInvocations(ctx context.Context, opts InvocationOpts) ([]model.Invocation, error) {
	query := "SELECT id, source, instance_id, host_id, tool_name, is_error, error, cwd, timestamp, metadata, turn_id, turn_sequence, turn_length FROM invocations WHERE 1=1"
	var args []any

	if !opts.Since.IsZero() {
		query += " AND timestamp >= ?"
		args = append(args, opts.Since.UTC().Format(time.RFC3339Nano))
	}
	if opts.Source != "" {
		query += " AND source = ?"
		args = append(args, opts.Source)
	}
	if opts.InstanceID != "" {
		query += " AND instance_id = ?"
		args = append(args, opts.InstanceID)
	}
	if opts.ToolName != "" {
		query += " AND tool_name = ?"
		args = append(args, opts.ToolName)
	}
	if opts.ErrorsOnly {
		query += " AND is_error = 1"
	}
	query += " ORDER BY timestamp DESC"
	if opts.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", opts.Limit)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list invocations: %w", err)
	}
	defer rows.Close()

	var invocations []model.Invocation
	for rows.Next() {
		var inv model.Invocation
		var instanceID, hostID, errStr, cwd, ts, metadata sql.NullString
		var isError int
		if err := rows.Scan(&inv.ID, &inv.Source, &instanceID, &hostID, &inv.ToolName, &isError, &errStr, &cwd, &ts, &metadata, &inv.TurnID, &inv.TurnSequence, &inv.TurnLength); err != nil {
			return nil, fmt.Errorf("scan invocation: %w", err)
		}
		inv.InstanceID = instanceID.String
		inv.HostID = hostID.String
		inv.IsError = isError != 0
		inv.Error = errStr.String
		inv.CWD = cwd.String
		if metadata.Valid && metadata.String != "" {
			inv.Metadata = []byte(metadata.String)
		}
		t, err := time.Parse(time.RFC3339Nano, ts.String)
		if err != nil {
			return nil, fmt.Errorf("parse timestamp %q: %w", ts.String, err)
		}
		inv.Timestamp = t
		invocations = append(invocations, inv)
	}
	return invocations, rows.Err()
}

// InvocationStats returns summary statistics about stored invocations.
func (s *SQLiteStore) InvocationStats(ctx context.Context) (InvocationStatsResult, error) {
	var st InvocationStatsResult

	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM invocations").Scan(&st.Total); err != nil {
		return st, fmt.Errorf("count invocations: %w", err)
	}

	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT tool_name) FROM invocations").Scan(&st.UniqueTools); err != nil {
		return st, fmt.Errorf("count unique tools: %w", err)
	}

	// Top sources (top 5).
	srcRows, err := s.db.QueryContext(ctx,
		"SELECT source, COUNT(*) as cnt FROM invocations GROUP BY source ORDER BY cnt DESC LIMIT 5")
	if err != nil {
		return st, fmt.Errorf("top sources: %w", err)
	}
	defer srcRows.Close()

	for srcRows.Next() {
		var nc NameCount
		if err := srcRows.Scan(&nc.Name, &nc.Count); err != nil {
			return st, fmt.Errorf("scan source: %w", err)
		}
		st.TopSources = append(st.TopSources, nc)
	}
	if err := srcRows.Err(); err != nil {
		return st, err
	}

	// Top tools (top 5).
	toolRows, err := s.db.QueryContext(ctx,
		"SELECT tool_name, COUNT(*) as cnt FROM invocations GROUP BY tool_name ORDER BY cnt DESC LIMIT 5")
	if err != nil {
		return st, fmt.Errorf("top tools: %w", err)
	}
	defer toolRows.Close()

	for toolRows.Next() {
		var nc NameCount
		if err := toolRows.Scan(&nc.Name, &nc.Count); err != nil {
			return st, fmt.Errorf("scan tool: %w", err)
		}
		st.TopTools = append(st.TopTools, nc)
	}
	if err := toolRows.Err(); err != nil {
		return st, err
	}

	// Date range.
	if st.Total > 0 {
		var earliest, latest string
		if err := s.db.QueryRowContext(ctx,
			"SELECT MIN(timestamp), MAX(timestamp) FROM invocations").Scan(&earliest, &latest); err != nil {
			return st, fmt.Errorf("date range: %w", err)
		}
		st.Earliest, _ = time.Parse(time.RFC3339Nano, earliest)
		st.Latest, _ = time.Parse(time.RFC3339Nano, latest)
	}

	// Time-window counts.
	now := time.Now().UTC()
	for _, w := range []struct {
		dur time.Duration
		dst *int
	}{
		{24 * time.Hour, &st.Last24h},
		{7 * 24 * time.Hour, &st.Last7d},
		{30 * 24 * time.Hour, &st.Last30d},
	} {
		since := now.Add(-w.dur).Format(time.RFC3339Nano)
		if err := s.db.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM invocations WHERE timestamp >= ?", since).Scan(w.dst); err != nil {
			return st, fmt.Errorf("count since %v: %w", w.dur, err)
		}
	}

	return st, nil
}

// ListTurns returns turns (grouped invocations) matching the given options.
// Each TurnRow represents one turn with its tool sequence.
func (s *SQLiteStore) ListTurns(ctx context.Context, opts TurnOpts) ([]TurnRow, error) {
	// Use a subquery ordered by turn_sequence to guarantee GROUP_CONCAT
	// produces tools in the correct execution order.
	where := "WHERE turn_id != '' AND turn_length > 0"
	var args []any

	if opts.MinLength > 0 {
		where += " AND turn_length >= ?"
		args = append(args, opts.MinLength)
	}
	if !opts.Since.IsZero() {
		where += " AND timestamp >= ?"
		args = append(args, opts.Since.UTC().Format(time.RFC3339Nano))
	}
	if opts.SessionID != "" {
		where += " AND instance_id = ?"
		args = append(args, opts.SessionID)
	}

	query := fmt.Sprintf(`SELECT turn_id, instance_id, turn_length, GROUP_CONCAT(tool_name, ' → ')
		FROM (SELECT * FROM invocations %s ORDER BY turn_sequence)
		GROUP BY turn_id ORDER BY turn_length DESC`, where)
	if opts.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", opts.Limit)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list turns: %w", err)
	}
	defer rows.Close()

	var turns []TurnRow
	for rows.Next() {
		var tr TurnRow
		var sessionID sql.NullString
		if err := rows.Scan(&tr.TurnID, &sessionID, &tr.Length, &tr.Tools); err != nil {
			return nil, fmt.Errorf("scan turn: %w", err)
		}
		tr.SessionID = sessionID.String
		if opts.Pattern != "" && fuzzToolSequence(tr.Tools) != opts.Pattern {
			continue
		}
		turns = append(turns, tr)
	}
	return turns, rows.Err()
}

// TurnPatternStats returns aggregated turn patterns with their counts.
func (s *SQLiteStore) TurnPatternStats(ctx context.Context, opts TurnOpts) ([]TurnPattern, error) {
	// First get all qualifying turns with their tool sequences.
	where := "WHERE turn_id != '' AND turn_length > 0"
	var args []any

	if opts.MinLength > 0 {
		where += " AND turn_length >= ?"
		args = append(args, opts.MinLength)
	}
	if !opts.Since.IsZero() {
		where += " AND timestamp >= ?"
		args = append(args, opts.Since.UTC().Format(time.RFC3339Nano))
	}

	query := fmt.Sprintf(`SELECT turn_id, instance_id, turn_length, GROUP_CONCAT(tool_name, ' → ')
		FROM (SELECT * FROM invocations %s ORDER BY turn_sequence)
		GROUP BY turn_id ORDER BY turn_length DESC`, where)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("turn patterns: %w", err)
	}
	defer rows.Close()

	// Collect turn tool sequences and fuzz to abstract patterns.
	type rawTurn struct {
		tools     string
		length    int
		sessionID string
	}
	patternMap := make(map[string]*TurnPattern)
	var patternOrder []string

	for rows.Next() {
		var turnID string
		var rt rawTurn
		var sessionID sql.NullString
		if err := rows.Scan(&turnID, &sessionID, &rt.length, &rt.tools); err != nil {
			return nil, fmt.Errorf("scan turn pattern: %w", err)
		}
		rt.sessionID = sessionID.String

		abstract := fuzzToolSequence(rt.tools)
		if tp, ok := patternMap[abstract]; ok {
			tp.Count++
			tp.TotalLength += rt.length
			tp.sessions[rt.sessionID] = true
		} else {
			tp := &TurnPattern{
				Pattern:     abstract,
				Count:       1,
				TotalLength: rt.length,
				sessions:    map[string]bool{rt.sessionID: true},
			}
			patternMap[abstract] = tp
			patternOrder = append(patternOrder, abstract)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var patterns []TurnPattern
	for _, key := range patternOrder {
		tp := patternMap[key]
		tp.AvgLength = float64(tp.TotalLength) / float64(tp.Count)
		tp.Sessions = len(tp.sessions)
		patterns = append(patterns, *tp)
	}

	// Sort by count descending.
	sortTurnPatterns(patterns)

	if opts.Limit > 0 && len(patterns) > opts.Limit {
		patterns = patterns[:opts.Limit]
	}

	return patterns, nil
}

// ToolTurnStats returns per-tool turn statistics for the paths --turns view.
func (s *SQLiteStore) ToolTurnStats(ctx context.Context, opts TurnOpts) ([]ToolTurnStat, error) {
	query := `SELECT tool_name, COUNT(*) as cnt,
		AVG(turn_length) as avg_len,
		SUM(CASE WHEN turn_length >= ? THEN 1 ELSE 0 END) as long_count
		FROM invocations
		WHERE turn_id != '' AND turn_length > 0`

	threshold := opts.MinLength
	if threshold <= 0 {
		threshold = 5
	}
	args := []any{threshold}

	if !opts.Since.IsZero() {
		query += " AND timestamp >= ?"
		args = append(args, opts.Since.UTC().Format(time.RFC3339Nano))
	}

	query += " GROUP BY tool_name ORDER BY cnt DESC"
	if opts.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", opts.Limit)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("tool turn stats: %w", err)
	}
	defer rows.Close()

	var stats []ToolTurnStat
	for rows.Next() {
		var ts ToolTurnStat
		if err := rows.Scan(&ts.ToolName, &ts.Count, &ts.AvgTurnLen, &ts.LongCount); err != nil {
			return nil, fmt.Errorf("scan tool turn stat: %w", err)
		}
		if ts.Count > 0 {
			ts.LongTurnPct = float64(ts.LongCount) / float64(ts.Count) * 100
		}
		stats = append(stats, ts)
	}
	return stats, rows.Err()
}

func (s *SQLiteStore) migrateV7() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS doc_mappings (
			id          TEXT PRIMARY KEY,
			pattern     TEXT NOT NULL,
			tool        TEXT NOT NULL DEFAULT '',
			doc_path    TEXT NOT NULL,
			doc_excerpt TEXT NOT NULL DEFAULT '',
			match_count INTEGER NOT NULL DEFAULT 0,
			created_at  TEXT NOT NULL,
			updated_at  TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_doc_mappings_tool ON doc_mappings(tool)`,
		`CREATE INDEX IF NOT EXISTS idx_doc_mappings_pattern ON doc_mappings(pattern)`,
		`UPDATE schema_version SET version = 7`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v7: %w", err)
		}
	}
	return nil
}

// SetDocMapping creates or updates a doc mapping.
func (s *SQLiteStore) SetDocMapping(ctx context.Context, dm model.DocMapping) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO doc_mappings (id, pattern, tool, doc_path, doc_excerpt, match_count, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, 0, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET pattern=?, tool=?, doc_path=?, doc_excerpt=?, updated_at=?`,
		dm.ID, dm.Pattern, dm.Tool, dm.DocPath, dm.DocExcerpt, now, now,
		dm.Pattern, dm.Tool, dm.DocPath, dm.DocExcerpt, now,
	)
	if err != nil {
		return fmt.Errorf("set doc mapping: %w", err)
	}
	return nil
}

// GetDocMappings returns all doc mappings.
func (s *SQLiteStore) GetDocMappings(ctx context.Context) ([]model.DocMapping, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, pattern, tool, doc_path, doc_excerpt, match_count, created_at, updated_at
		 FROM doc_mappings ORDER BY match_count DESC, updated_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list doc mappings: %w", err)
	}
	defer rows.Close()

	var results []model.DocMapping
	for rows.Next() {
		var dm model.DocMapping
		var createdAt, updatedAt string
		if err := rows.Scan(&dm.ID, &dm.Pattern, &dm.Tool, &dm.DocPath, &dm.DocExcerpt,
			&dm.MatchCount, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan doc mapping: %w", err)
		}
		dm.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		dm.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		results = append(results, dm)
	}
	return results, rows.Err()
}

// DeleteDocMapping removes a doc mapping by ID.
func (s *SQLiteStore) DeleteDocMapping(ctx context.Context, id string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM doc_mappings WHERE id = ?`, id)
	if err != nil {
		return false, fmt.Errorf("delete doc mapping: %w", err)
	}
	n, _ := result.RowsAffected()
	return n > 0, nil
}

// SuggestDocs returns doc mappings matching a tool name and/or error text.
// Matches on: exact tool match, pattern LIKE match against error text, or pattern LIKE match against tool name.
func (s *SQLiteStore) SuggestDocs(ctx context.Context, tool, errorText string) ([]model.DocMapping, error) {
	query := `SELECT id, pattern, tool, doc_path, doc_excerpt, match_count, created_at, updated_at
		FROM doc_mappings WHERE 1=1`
	var args []any

	if tool != "" {
		// Match mappings for this specific tool, or mappings with no tool filter
		query += ` AND (tool = ? OR tool = '')`
		args = append(args, tool)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("suggest docs: %w", err)
	}
	defer rows.Close()

	var all []model.DocMapping
	for rows.Next() {
		var dm model.DocMapping
		var createdAt, updatedAt string
		if err := rows.Scan(&dm.ID, &dm.Pattern, &dm.Tool, &dm.DocPath, &dm.DocExcerpt,
			&dm.MatchCount, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan doc mapping: %w", err)
		}
		dm.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		dm.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		all = append(all, dm)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Filter by pattern match against tool name or error text
	var matched []model.DocMapping
	for _, dm := range all {
		if matchesPattern(dm.Pattern, tool) || matchesPattern(dm.Pattern, errorText) {
			matched = append(matched, dm)
		}
	}
	return matched, nil
}

// matchesPattern checks if text matches a pattern using glob-style matching.
// Supports * as wildcard.
func matchesPattern(pattern, text string) bool {
	if pattern == "" || text == "" {
		return false
	}
	// Exact match
	if pattern == text {
		return true
	}
	// Contains match (pattern appears as substring)
	if strings.Contains(text, pattern) {
		return true
	}
	// Glob-style: convert * to match anything
	if strings.Contains(pattern, "*") {
		parts := strings.Split(pattern, "*")
		idx := 0
		for _, part := range parts {
			if part == "" {
				continue
			}
			found := strings.Index(text[idx:], part)
			if found < 0 {
				return false
			}
			idx += found + len(part)
		}
		return true
	}
	return false
}

// IncrementDocMatchCount bumps the match_count for a doc mapping.
func (s *SQLiteStore) IncrementDocMatchCount(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE doc_mappings SET match_count = match_count + 1, updated_at = ? WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339Nano), id,
	)
	if err != nil {
		return fmt.Errorf("increment doc match count: %w", err)
	}
	return nil
}

// StrugglingTools returns tools with high failure rates.
func (s *SQLiteStore) StrugglingTools(ctx context.Context, opts StrugglingOpts) ([]model.StrugglingTool, error) {
	minFails := opts.MinFails
	if minFails <= 0 {
		minFails = 3
	}

	query := `SELECT
		i.tool_name,
		SUM(CASE WHEN i.is_error = 1 THEN 1 ELSE 0 END) as failures,
		COUNT(*) as total,
		COUNT(DISTINCT i.instance_id) as sessions
	FROM invocations i WHERE 1=1`
	var args []any

	if !opts.Since.IsZero() {
		query += ` AND i.timestamp >= ?`
		args = append(args, opts.Since.UTC().Format(time.RFC3339Nano))
	}
	if opts.SessionID != "" {
		query += ` AND i.instance_id = ?`
		args = append(args, opts.SessionID)
	}

	query += ` GROUP BY i.tool_name HAVING failures >= ?`
	args = append(args, minFails)
	query += ` ORDER BY CAST(failures AS REAL) / CAST(total AS REAL) DESC`

	if opts.Limit > 0 {
		query += fmt.Sprintf(` LIMIT %d`, opts.Limit)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("struggling tools: %w", err)
	}
	defer rows.Close()

	var results []model.StrugglingTool
	for rows.Next() {
		var st model.StrugglingTool
		if err := rows.Scan(&st.ToolName, &st.Failures, &st.Total, &st.Sessions); err != nil {
			return nil, fmt.Errorf("scan struggling tool: %w", err)
		}
		if st.Total > 0 {
			st.FailureRate = float64(st.Failures) / float64(st.Total)
		}
		results = append(results, st)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Check which tools have doc mappings
	docRows, err := s.db.QueryContext(ctx, `SELECT DISTINCT tool FROM doc_mappings WHERE tool != ''`)
	if err == nil {
		defer docRows.Close()
		docTools := make(map[string]bool)
		for docRows.Next() {
			var t string
			if err := docRows.Scan(&t); err == nil {
				docTools[t] = true
			}
		}
		for i := range results {
			results[i].HasDoc = docTools[results[i].ToolName]
		}
	}

	return results, nil
}

// Close releases the database connection.
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

// fuzzToolSequence collapses consecutive repeated tool names in a sequence
// like "Grep → Read → Read → Read → Edit" into "Grep → Read{3+} → Edit".
func fuzzToolSequence(tools string) string {
	parts := strings.Split(tools, " → ")
	if len(parts) <= 1 {
		return tools
	}

	var result []string
	i := 0
	for i < len(parts) {
		name := parts[i]
		count := 1
		for i+count < len(parts) && parts[i+count] == name {
			count++
		}
		if count >= 2 {
			result = append(result, fmt.Sprintf("%s{%d+}", name, count))
		} else {
			result = append(result, name)
		}
		i += count
	}
	return strings.Join(result, " → ")
}

// sortTurnPatterns sorts patterns by count descending.
func sortTurnPatterns(patterns []TurnPattern) {
	sort.Slice(patterns, func(i, j int) bool {
		return patterns[i].Count > patterns[j].Count
	})
}

// boolToInt converts a bool to an integer for SQLite storage.
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nullableString returns nil for empty strings, otherwise the string value.
func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// nullableJSON returns nil for nil/empty JSON, otherwise the string representation.
func nullableJSON(data []byte) any {
	if len(data) == 0 {
		return nil
	}
	return string(data)
}
