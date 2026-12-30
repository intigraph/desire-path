package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// ErrNeedsMigration says the store does not exist yet, or has an older schema
// than this release. NewCurrent returns it instead of creating or migrating,
// so a caller under a time limit can leave that work to a caller without one.
var ErrNeedsMigration = errors.New("store needs to be created or migrated")

// migrationStep is one statement of a migration. A step whose effect is
// already in the store is skipped: an older release ran each statement on
// its own, so a process stopped half way left part of a migration applied
// with the old version number, and the migration must still finish.
type migrationStep struct {
	sql string
	// table and column name the column an ADD COLUMN step adds.
	table, column string
	// skip, when set, reports that the step's effect is already there.
	skip func(ctx context.Context, q queryRower) (bool, error)
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type migration struct {
	version int
	steps   []migrationStep
}

func stmt(sql string) migrationStep { return migrationStep{sql: sql} }

func addColumn(table, column, decl string) migrationStep {
	return migrationStep{
		sql:   fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, decl),
		table: table, column: column,
	}
}

// aliasesRebuilt: the v3 rebuild of aliases is complete when aliases has the
// columns it added.
func aliasesRebuilt(ctx context.Context, q queryRower) (bool, error) {
	return hasColumn(ctx, q, "aliases", "match_kind")
}

// migrations are applied in order. Each runs in one transaction that also
// writes its version, so a process stopped at any point leaves the store at
// the version before it.
var migrations = []migration{
	{1, []migrationStep{
		stmt(`CREATE TABLE IF NOT EXISTS desires (
			id         TEXT PRIMARY KEY,
			tool_name  TEXT NOT NULL,
			tool_input TEXT,
			error      TEXT NOT NULL,
			source     TEXT,
			session_id TEXT,
			cwd        TEXT,
			timestamp  TEXT NOT NULL,
			metadata   TEXT
		)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_desires_tool_name ON desires(tool_name)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_desires_source ON desires(source)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_desires_timestamp ON desires(timestamp)`),
		stmt(`CREATE TABLE IF NOT EXISTS aliases (
			from_name  TEXT PRIMARY KEY,
			to_name    TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`),
	}},
	{2, []migrationStep{
		stmt(`CREATE TABLE IF NOT EXISTS invocations (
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
		)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_invocations_source ON invocations(source)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_invocations_instance_id ON invocations(instance_id)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_invocations_tool_name ON invocations(tool_name)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_invocations_timestamp ON invocations(timestamp)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_invocations_is_error ON invocations(is_error)`),
	}},
	{3, []migrationStep{
		// Recreate aliases with a composite key and new columns.
		{sql: `CREATE TABLE IF NOT EXISTS aliases_v3 (
			from_name  TEXT NOT NULL,
			to_name    TEXT NOT NULL,
			tool       TEXT NOT NULL DEFAULT '',
			param      TEXT NOT NULL DEFAULT '',
			command    TEXT NOT NULL DEFAULT '',
			match_kind TEXT NOT NULL DEFAULT '',
			message    TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			PRIMARY KEY (from_name, tool, param, command, match_kind)
		)`, skip: aliasesRebuilt},
		{sql: `INSERT OR IGNORE INTO aliases_v3 (from_name, to_name, tool, param, command, match_kind, message, created_at)
			SELECT from_name, to_name, '', '', '', '', '', created_at FROM aliases`,
			skip: func(ctx context.Context, q queryRower) (bool, error) {
				if ok, err := hasTable(ctx, q, "aliases"); err != nil || !ok {
					return true, err // already dropped by a stopped run
				}
				return aliasesRebuilt(ctx, q)
			}},
		{sql: `DROP TABLE IF EXISTS aliases`, skip: aliasesRebuilt},
		{sql: `ALTER TABLE aliases_v3 RENAME TO aliases`, skip: aliasesRebuilt},
		stmt(`CREATE INDEX IF NOT EXISTS idx_aliases_tool_command ON aliases(tool, command)`),
	}},
	{4, []migrationStep{
		addColumn("desires", "category", "TEXT"),
		stmt(`CREATE INDEX IF NOT EXISTS idx_desires_category ON desires(category)`),
	}},
	{5, []migrationStep{
		addColumn("invocations", "turn_id", "TEXT NOT NULL DEFAULT ''"),
		addColumn("invocations", "turn_sequence", "INTEGER NOT NULL DEFAULT 0"),
		addColumn("invocations", "turn_length", "INTEGER NOT NULL DEFAULT 0"),
		stmt(`CREATE INDEX IF NOT EXISTS idx_invocations_turn_id ON invocations(turn_id)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_invocations_turn_length ON invocations(turn_length)`),
	}},
	{6, []migrationStep{
		stmt(`CREATE TABLE IF NOT EXISTS recoveries (
			id         TEXT PRIMARY KEY,
			tool_name  TEXT NOT NULL,
			desire_id  TEXT,
			timestamp  TEXT NOT NULL
		)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_recoveries_tool_name ON recoveries(tool_name)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_recoveries_timestamp ON recoveries(timestamp)`),
	}},
	{7, []migrationStep{
		stmt(`CREATE TABLE IF NOT EXISTS doc_mappings (
			id          TEXT PRIMARY KEY,
			pattern     TEXT NOT NULL,
			tool        TEXT NOT NULL DEFAULT '',
			doc_path    TEXT NOT NULL,
			doc_excerpt TEXT NOT NULL DEFAULT '',
			match_count INTEGER NOT NULL DEFAULT 0,
			created_at  TEXT NOT NULL,
			updated_at  TEXT NOT NULL
		)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_doc_mappings_tool ON doc_mappings(tool)`),
		stmt(`CREATE INDEX IF NOT EXISTS idx_doc_mappings_pattern ON doc_mappings(pattern)`),
	}},
	// v8 keeps the recovering call's input next to the failure it recovered,
	// so argument-value corrections can be counted.
	{8, []migrationStep{
		addColumn("recoveries", "tool_input", "TEXT"),
		addColumn("recoveries", "changed_keys", "TEXT"),
		addColumn("recoveries", "category", "TEXT"),
		stmt(`CREATE INDEX IF NOT EXISTS idx_recoveries_category ON recoveries(category)`),
	}},
}

// schemaVersion is the version the last migration writes.
var schemaVersion = migrations[len(migrations)-1].version

// afterMigrationStatement, when set by a test, runs after each statement of
// a migration's transaction (the version table, every step, then the version
// write), before the commit. An error it returns aborts the migration.
var afterMigrationStatement func(version, statement int) error

// migrate brings the store up to the current version.
func (s *SQLiteStore) migrate() error {
	if err := s.migrateTo(schemaVersion); err != nil {
		return err
	}
	// Not a schema version: older releases refuse a version they do not know, and
	// this changes no data. A failure here only leaves the lookup slower.
	_, _ = s.db.Exec(failureSessionIndexSQL)
	return nil
}

// migrateTo applies the migrations up to and including version target.
func (s *SQLiteStore) migrateTo(target int) error {
	ctx := context.Background()
	ver, err := readVersion(ctx, s.db)
	if err != nil {
		return fmt.Errorf("read version: %w", err)
	}
	for _, m := range migrations {
		if m.version > target {
			break
		}
		if m.version <= ver {
			continue
		}
		if err := s.applyMigration(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

// migrateOne applies the single migration of the given version.
func (s *SQLiteStore) migrateOne(version int) error {
	for _, m := range migrations {
		if m.version == version {
			return s.applyMigration(context.Background(), m)
		}
	}
	return fmt.Errorf("no migration v%d", version)
}

// applyMigration runs m in one immediate transaction: the write lock is taken
// first (waiting up to the busy timeout), the version is read again under it
// so a migration another process finished meanwhile is not repeated, and the
// version is written in the same transaction as the steps.
func (s *SQLiteStore) applyMigration(ctx context.Context, m migration) (err error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migrate v%d: %w", m.version, err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("migrate v%d: begin: %w", m.version, err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	n := 0
	seam := func() error {
		n++
		if afterMigrationStatement != nil {
			return afterMigrationStatement(m.version, n)
		}
		return nil
	}

	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER NOT NULL
	)`); err != nil {
		return fmt.Errorf("migrate v%d: create version table: %w", m.version, err)
	}
	if err := seam(); err != nil {
		return fmt.Errorf("migrate v%d: %w", m.version, err)
	}
	ver, err := readVersion(ctx, conn)
	if err != nil {
		return fmt.Errorf("migrate v%d: read version: %w", m.version, err)
	}
	if ver >= m.version {
		return nil
	}

	for _, st := range m.steps {
		skip := false
		if st.column != "" {
			skip, err = hasColumn(ctx, conn, st.table, st.column)
		} else if st.skip != nil {
			skip, err = st.skip(ctx, conn)
		}
		if err != nil {
			return fmt.Errorf("migrate v%d: %w", m.version, err)
		}
		if !skip {
			if _, err := conn.ExecContext(ctx, st.sql); err != nil {
				return fmt.Errorf("migrate v%d: %w", m.version, err)
			}
		}
		if err := seam(); err != nil {
			return fmt.Errorf("migrate v%d: %w", m.version, err)
		}
	}

	res, err := conn.ExecContext(ctx, `UPDATE schema_version SET version = ?`, m.version)
	if err == nil {
		var rows int64
		if rows, err = res.RowsAffected(); err == nil && rows == 0 {
			_, err = conn.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (?)`, m.version)
		}
	}
	if err != nil {
		return fmt.Errorf("migrate v%d: write version: %w", m.version, err)
	}
	if err := seam(); err != nil {
		return fmt.Errorf("migrate v%d: %w", m.version, err)
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("migrate v%d: commit: %w", m.version, err)
	}
	committed = true
	return nil
}

// migrationStatements is how many statements afterMigrationStatement sees
// for the migration of the given version.
func migrationStatements(version int) int {
	for _, m := range migrations {
		if m.version == version {
			return len(m.steps) + 2
		}
	}
	return 0
}

// readVersion is the store's schema version; 0 for a store without one.
func readVersion(ctx context.Context, q queryRower) (int, error) {
	ok, err := hasTable(ctx, q, "schema_version")
	if err != nil || !ok {
		return 0, err
	}
	var ver int
	err = q.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_version`).Scan(&ver)
	return ver, err
}

func hasTable(ctx context.Context, q queryRower, name string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n)
	return n > 0, err
}

func hasColumn(ctx context.Context, q queryRower, table, column string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n)
	return n > 0, err
}

// NewCurrent opens an existing store that already has the current schema. It
// never creates the file, a table or a column: a store that is missing or
// older returns ErrNeedsMigration. It is the open of a tool-call hook, whose
// time limit could otherwise stop a migration on every call; New, run by
// any ordinary command, creates and migrates the store.
func NewCurrent(dbPath string) (*SQLiteStore, error) {
	return newCurrent(dbPath, false)
}

func newCurrent(dbPath string, immediate bool) (*SQLiteStore, error) {
	path, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, fmt.Errorf("resolve database: %w", err)
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: no database at %s yet", ErrNeedsMigration, dbPath)
	} else if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	u := url.URL{Scheme: "file", Path: path}
	// mode=rw: open read-write, but never create the file.
	query := url.Values{"mode": {"rw"}, "_pragma": {"busy_timeout(5000)"}}
	if immediate {
		query.Set("_txlock", "immediate")
	}
	u.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)
	ver, err := readVersion(context.Background(), db)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("read schema version: %w", err)
	}
	if ver < schemaVersion {
		db.Close()
		return nil, fmt.Errorf("%w: schema %d, this release needs %d", ErrNeedsMigration, ver, schemaVersion)
	}
	return &SQLiteStore{db: db}, nil
}

// SchemaStatus is what a local store's file says about its schema, read
// without creating or migrating anything.
type SchemaStatus struct {
	// Exists is false when there is no database file yet.
	Exists bool `json:"exists"`
	// Version is the store's schema version; 0 when it does not exist.
	Version int `json:"schema"`
	// Current is the schema version this release writes.
	Current int `json:"current_schema"`
	// LastWrite is the modification time of the database file. A hook that
	// misses does not touch the file, so this is about when recording stopped.
	LastWrite time.Time `json:"last_write,omitzero"`
}

// NeedsMigration says the store must be created or migrated before a hook
// can record to it.
func (st SchemaStatus) NeedsMigration() bool { return !st.Exists || st.Version < st.Current }

// Status reads the schema version of the store at dbPath. It never creates
// the file, a table or a column.
func Status(dbPath string) (SchemaStatus, error) {
	st := SchemaStatus{Current: schemaVersion}
	path, err := filepath.Abs(dbPath)
	if err != nil {
		return st, fmt.Errorf("resolve database: %w", err)
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("open database: %w", err)
	}
	st.Exists, st.LastWrite = true, info.ModTime()
	u := url.URL{Scheme: "file", Path: path}
	u.RawQuery = url.Values{"mode": {"ro"}, "_pragma": {"busy_timeout(5000)"}}.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return st, fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	if st.Version, err = readVersion(context.Background(), db); err != nil {
		return st, fmt.Errorf("read schema version: %w", err)
	}
	return st, nil
}

// Migrate creates the store at dbPath or brings it to the current schema,
// with no time limit, and returns the schema version before and after. A
// store already current is left as it is.
func Migrate(dbPath string) (from, to int, err error) {
	st, err := Status(dbPath)
	if err != nil {
		return 0, 0, err
	}
	s, err := New(dbPath)
	if err != nil {
		return st.Version, st.Version, err
	}
	defer s.Close()
	to, err = readVersion(context.Background(), s.db)
	return st.Version, to, err
}
