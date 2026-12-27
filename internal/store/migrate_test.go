package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
)

// storeAtVersion builds a fresh store at path whose schema is exactly version.
func storeAtVersion(t *testing.T, path string, version int) {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if err := (&SQLiteStore{db: db}).migrateTo(version); err != nil {
		t.Fatalf("build store at v%d: %v", version, err)
	}
	if got := rawVersion(t, path); got != version {
		t.Fatalf("built store at v%d, reads v%d", version, got)
	}
}

// rawVersion reads the schema version without opening a store.
func rawVersion(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ver, err := readVersion(context.Background(), db)
	if err != nil {
		t.Fatalf("read version: %v", err)
	}
	return ver
}

// assertOpensAndRecords is "the next call": the store opens, reaches the
// current schema, records a call and its failure, and reads them back. The
// hook's own open then accepts it.
func assertOpensAndRecords(t *testing.T, path string) {
	t.Helper()
	ctx := context.Background()
	s, err := New(path)
	if err != nil {
		t.Fatalf("next open: %v", err)
	}
	defer s.Close()
	if got := rawVersion(t, path); got != schemaVersion {
		t.Fatalf("after next open: v%d, want v%d", got, schemaVersion)
	}
	now := time.Now().UTC()
	if err := s.RecordInvocation(ctx, model.Invocation{ID: "next", Source: "test", ToolName: "Bash",
		IsError: true, Error: "boom", Timestamp: now, TurnID: "turn", TurnSequence: 1, TurnLength: 2}); err != nil {
		t.Fatalf("record invocation: %v", err)
	}
	if err := s.RecordDesire(ctx, model.Desire{ID: "next", ToolName: "Bash", Error: "boom", Timestamp: now}); err != nil {
		t.Fatalf("record desire: %v", err)
	}
	invs, err := s.ListInvocations(ctx, InvocationOpts{})
	if err != nil || len(invs) != 1 || invs[0].TurnID != "turn" {
		t.Fatalf("invocations = %+v, %v", invs, err)
	}
	ds, err := s.ListDesires(ctx, ListOpts{})
	if err != nil || len(ds) != 1 {
		t.Fatalf("desires = %+v, %v", ds, err)
	}
	hook, err := NewCurrent(path)
	if err != nil {
		t.Fatalf("hook open after the next open: %v", err)
	}
	hook.Close()
}

// Every migration, stopped after every one of its statements, leaves the
// version before it; the next open finishes it and the next call is recorded.
func TestMigrationAbortedAfterEachStatement(t *testing.T) {
	defer func() { afterMigrationStatement = nil }()
	for _, m := range migrations {
		for n := 1; n <= migrationStatements(m.version); n++ {
			t.Run(fmt.Sprintf("v%d/after-%d", m.version, n), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "desires.db")
				storeAtVersion(t, path, m.version-1)
				stop := errors.New("stopped")
				afterMigrationStatement = func(v, i int) error {
					if v == m.version && i == n {
						return stop
					}
					return nil
				}
				if _, err := New(path); !errors.Is(err, stop) {
					t.Fatalf("open with the stop: %v", err)
				}
				afterMigrationStatement = nil
				if got := rawVersion(t, path); got != m.version-1 {
					t.Fatalf("stopped v%d after statement %d left v%d", m.version, n, got)
				}
				if _, err := NewCurrent(path); !errors.Is(err, ErrNeedsMigration) {
					t.Fatalf("hook open of the stopped store: %v", err)
				}
				assertOpensAndRecords(t, path)
			})
		}
	}
}

const childEnv = "DP_TEST_MIGRATION_STOP"

// TestMigrationChildProcess is the child of TestMigrationKilledAfterEachStatement:
// it opens the store and exits the process, with the transaction still open,
// after the statement named in its environment.
func TestMigrationChildProcess(t *testing.T) {
	spec := os.Getenv(childEnv)
	if spec == "" {
		t.Skip("run only as a child process")
	}
	parts := strings.Split(spec, "|")
	version, _ := strconv.Atoi(parts[1])
	n, _ := strconv.Atoi(parts[2])
	afterMigrationStatement = func(v, i int) error {
		if v == version && i == n {
			os.Exit(7) // no rollback, no close: as the hook limit ends a process
		}
		return nil
	}
	_, err := New(parts[0])
	t.Fatalf("child was not stopped: %v", err)
}

// The same with the process itself ended after each statement, as the hook
// time limit ends dp: SQLite rolls the open transaction back on the next open.
func TestMigrationKilledAfterEachStatement(t *testing.T) {
	if testing.Short() {
		t.Skip("starts one process per statement")
	}
	for _, m := range migrations {
		for n := 1; n <= migrationStatements(m.version); n++ {
			t.Run(fmt.Sprintf("v%d/after-%d", m.version, n), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "desires.db")
				storeAtVersion(t, path, m.version-1)
				cmd := exec.Command(os.Args[0], "-test.run=^TestMigrationChildProcess$")
				cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%s|%d|%d", childEnv, path, m.version, n))
				out, err := cmd.CombinedOutput()
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 7 {
					t.Fatalf("child did not stop after statement %d: %v\n%s", n, err, out)
				}
				if _, err := NewCurrent(path); !errors.Is(err, ErrNeedsMigration) {
					t.Fatalf("hook open of the stopped store: %v", err)
				}
				if got := rawVersion(t, path); got != m.version-1 {
					t.Fatalf("killed v%d after statement %d left v%d", m.version, n, got)
				}
				assertOpensAndRecords(t, path)
			})
		}
	}
}

// An older release ran each statement on its own. A store it left after any
// statement of any migration, with the old version, must be repaired: columns
// and tables already there are skipped, then the version is recorded.
func TestHalfAppliedMigrationIsRepaired(t *testing.T) {
	for _, m := range migrations {
		for k := 1; k <= len(m.steps); k++ {
			t.Run(fmt.Sprintf("v%d/first-%d", m.version, k), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "desires.db")
				storeAtVersion(t, path, m.version-1)
				db, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				for _, st := range m.steps[:k] {
					if _, err := db.Exec(st.sql); err != nil {
						t.Fatalf("old-style statement: %v", err)
					}
				}
				db.Close()
				assertOpensAndRecords(t, path)
			})
		}
	}
}

// The store measured in the field: v5 stopped after its first column, so
// every open failed with "duplicate column name: turn_id".
func TestBrokenV5StoreIsRepaired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desires.db")
	storeAtVersion(t, path, 4)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO invocations (id, source, tool_name, timestamp) VALUES ('before', 'cc', 'Read', '2026-12-25T04:56:00Z');
		ALTER TABLE invocations ADD COLUMN turn_id TEXT NOT NULL DEFAULT ''`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE invocations ADD COLUMN turn_id TEXT NOT NULL DEFAULT ''`); err == nil ||
		!strings.Contains(err.Error(), "duplicate column name: turn_id") {
		t.Fatalf("not the broken state: %v", err)
	}
	db.Close()

	s, err := New(path)
	if err != nil {
		t.Fatalf("open broken v5 store: %v", err)
	}
	invs, err := s.ListInvocations(context.Background(), InvocationOpts{})
	s.Close()
	if err != nil || len(invs) != 1 || invs[0].ID != "before" {
		t.Fatalf("earlier record lost: %+v, %v", invs, err)
	}
	// "before" is still there, so the next call makes two.
	s, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordInvocation(context.Background(), model.Invocation{ID: "after", Source: "cc", ToolName: "Read",
		Timestamp: time.Now(), TurnID: "t", TurnSequence: 1, TurnLength: 1}); err != nil {
		t.Fatalf("record after repair: %v", err)
	}
	invs, err = s.ListInvocations(context.Background(), InvocationOpts{})
	s.Close()
	if err != nil || len(invs) != 2 {
		t.Fatalf("after repair: %+v, %v", invs, err)
	}
}

// The hook's open creates nothing and migrates nothing.
func TestNewCurrentNeverCreatesOrMigrates(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "sub", "desires.db")
	if _, err := NewCurrent(missing); !errors.Is(err, ErrNeedsMigration) {
		t.Fatalf("missing store: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(missing)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("hook open created %s: %v", filepath.Dir(missing), err)
	}

	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewCurrent(empty); !errors.Is(err, ErrNeedsMigration) {
		t.Fatalf("empty file: %v", err)
	}
	if info, err := os.Stat(empty); err != nil || info.Size() != 0 {
		t.Fatalf("hook open wrote to the empty file: %v %v", info, err)
	}

	old := filepath.Join(dir, "old.db")
	storeAtVersion(t, old, schemaVersion-1)
	if _, err := NewCurrent(old); !errors.Is(err, ErrNeedsMigration) {
		t.Fatalf("older store: %v", err)
	}
	if got := rawVersion(t, old); got != schemaVersion-1 {
		t.Fatalf("hook open migrated the store to v%d", got)
	}

	current := filepath.Join(dir, "current.db")
	storeAtVersion(t, current, schemaVersion)
	s, err := NewCurrent(current)
	if err != nil {
		t.Fatalf("current store: %v", err)
	}
	defer s.Close()
	if err := s.RecordInvocation(context.Background(), model.Invocation{ID: "x", Source: "t", ToolName: "Bash", Timestamp: time.Now()}); err != nil {
		t.Fatalf("hook record: %v", err)
	}
}

// Two processes may find the same old store. The second waits for the first
// one's write lock and does not apply the migration again.
func TestConcurrentMigrationRunsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desires.db")
	storeAtVersion(t, path, 4)
	const openers = 4
	done := make(chan error, openers)
	for range openers {
		go func() {
			s, err := New(path)
			if err == nil {
				s.Close()
			}
			done <- err
		}()
	}
	for range openers {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	assertOpensAndRecords(t, path)
}
