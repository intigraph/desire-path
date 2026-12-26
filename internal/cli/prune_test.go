package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/legend"
	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/store"
)

// pruneFixture is a database with one invocation 60 days old and one from
// now, both with a stored response, and a config file it controls.
type pruneFixture struct {
	t      *testing.T
	db     string
	config string
}

func newPruneFixture(t *testing.T) *pruneFixture {
	t.Helper()
	dir := t.TempDir()
	f := &pruneFixture{t: t, db: filepath.Join(dir, "dp.db"), config: filepath.Join(dir, "config.toml")}
	s, err := store.New(f.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, inv := range []model.Invocation{
		{ID: "old", Source: "claude-code", ToolName: "mcp__fictional__lookup", Timestamp: time.Now().Add(-60 * 24 * time.Hour), Metadata: []byte(`{"tool_response":"old private text"}`)},
		{ID: "new", Source: "claude-code", ToolName: "mcp__fictional__lookup", Timestamp: time.Now(), Metadata: []byte(`{"tool_response":"new private text"}`)},
	} {
		if err := s.RecordInvocation(context.Background(), inv); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	oldCfg := configPath
	configPath = f.config
	t.Cleanup(func() {
		configPath = oldCfg
		pruneDays, pruneDryRun, pruneVacuum, jsonOutput = -1, false, false, false
	})
	return f
}

func (f *pruneFixture) writeConfig(body string) {
	f.t.Helper()
	if err := os.WriteFile(f.config, []byte(body), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *pruneFixture) run(args ...string) (string, error) {
	f.t.Helper()
	pruneDays, pruneDryRun, pruneVacuum, jsonOutput = -1, false, false, false
	pruneCmd.Flags().Lookup("days").Changed = false // cobra keeps it across runs
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	defer rootCmd.SetOut(nil)
	rootCmd.SetArgs(append([]string{"prune", "--db", f.db}, args...))
	err := rootCmd.Execute()
	return out.String(), err
}

func (f *pruneFixture) hasResponse(id string) bool {
	f.t.Helper()
	s, err := store.NewReadOnly(f.db)
	if err != nil {
		f.t.Fatal(err)
	}
	defer s.Close()
	invs, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
	if err != nil {
		f.t.Fatal(err)
	}
	for _, inv := range invs {
		if inv.ID == id {
			return strings.Contains(string(inv.Metadata), "private text")
		}
	}
	f.t.Fatalf("invocation %s is gone; prune must keep the row", id)
	return false
}

func (f *pruneFixture) schemaVersion() int64 {
	f.t.Helper()
	return f.exportMark().SchemaVersion
}

// exportMark is the mark an export that starts now would write.
func (f *pruneFixture) exportMark() exportMark {
	f.t.Helper()
	s, err := store.NewReadOnly(f.db)
	if err != nil {
		f.t.Fatal(err)
	}
	defer s.Close()
	m, err := newExportMark(context.Background(), s)
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

// export runs the dp entity-use command, with an empty gazetteer.
func (f *pruneFixture) export() {
	f.t.Helper()
	gaz := filepath.Join(filepath.Dir(f.db), "gazetteer.json")
	if err := legend.Write(gaz, legend.File{Generated: time.Now(), Entries: []legend.Entry{{IRI: "http://example.test/a", Label: "example-a", Type: "Service"}}}); err != nil {
		f.t.Fatal(err)
	}
	entityUseJobs, entityUseKinds, entityUseUntil, jsonOutput = "", "", "", false
	rootCmd.SetArgs([]string{"entity-use", "--db", f.db, "--gazetteer", gaz})
	var err error
	captureStdout(f.t, func() { err = rootCmd.Execute() })
	if err != nil {
		f.t.Fatalf("entity-use: %v", err)
	}
}

// exec runs SQL on the database directly, to renumber rows.
func (f *pruneFixture) exec(stmts ...string) {
	f.t.Helper()
	db, err := sql.Open("sqlite", f.db)
	if err != nil {
		f.t.Fatal(err)
	}
	defer db.Close()
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			f.t.Fatalf("%s: %v", q, err)
		}
	}
}

func TestPruneOffByDefault(t *testing.T) {
	f := newPruneFixture(t)
	out, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Retention is off") {
		t.Errorf("output: %s", out)
	}
	if !f.hasResponse("old") {
		t.Error("prune with retention off dropped text")
	}
}

func TestPruneDropsOldResponses(t *testing.T) {
	f := newPruneFixture(t)
	f.writeConfig("response_retention_days = 30\n")
	out, err := f.run("--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Would drop") || !strings.Contains(out, "1 invocations") || !f.hasResponse("old") {
		t.Fatalf("dry run: %s", out)
	}
	out, err = f.run("--json", "--vacuum")
	if err != nil {
		t.Fatal(err)
	}
	var report pruneReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("report %s: %v", out, err)
	}
	if report.RetentionDays != 30 || report.Pruned.Invocations != 1 || !report.Vacuumed || report.SizeBefore.Bytes == 0 {
		t.Errorf("report = %+v", report)
	}
	if f.hasResponse("old") {
		t.Error("old response kept")
	}
	if !f.hasResponse("new") {
		t.Error("new response dropped")
	}
}

func TestPruneDaysFlagOverridesConfig(t *testing.T) {
	f := newPruneFixture(t)
	f.writeConfig("response_retention_days = 90\n")
	if _, err := f.run(); err != nil {
		t.Fatal(err)
	}
	if !f.hasResponse("old") {
		t.Fatal("90-day retention dropped a 60-day-old response")
	}
	if _, err := f.run("--days", "30"); err != nil {
		t.Fatal(err)
	}
	if f.hasResponse("old") {
		t.Error("--days 30 kept a 60-day-old response")
	}
}

func TestPruneWaitsForEntityUseExport(t *testing.T) {
	f := newPruneFixture(t)
	f.writeConfig("response_retention_days = 30\n[entity_use]\nenabled = true\nread_tools = [\"mcp__fictional__*\"]\n")

	_, err := f.run()
	if err == nil || !strings.Contains(err.Error(), "has not run") {
		t.Fatalf("prune before any export: %v", err)
	}
	if !f.hasResponse("old") {
		t.Fatal("refused prune dropped text")
	}

	sv := f.schemaVersion()
	// An export that read only up to 45 days ago does not cover a 30-day cutoff.
	if err := advanceExportMark(f.db, exportMark{Until: time.Now().Add(-45 * 24 * time.Hour), MaxRowID: 2, SchemaVersion: sv}); err != nil {
		t.Fatal(err)
	}
	_, err = f.run()
	if err == nil || !strings.Contains(err.Error(), "only up to") {
		t.Fatalf("prune past the export: %v", err)
	}
	if !f.hasResponse("old") {
		t.Fatal("refused prune dropped text")
	}

	// A covering export that started before the old row was written (rowid
	// 1 is "old", so a mark at rowid 0 saw neither) leaves it alone.
	if err := os.Remove(exportMarkPath(f.db)); err != nil {
		t.Fatal(err)
	}
	if err := advanceExportMark(f.db, exportMark{Until: time.Now(), MaxRowID: 0, SchemaVersion: sv}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.run(); err != nil {
		t.Fatal(err)
	}
	if !f.hasResponse("old") {
		t.Fatal("prune dropped a row the export had not read")
	}

	if err := advanceExportMark(f.db, exportMark{Until: time.Now().Add(time.Second), MaxRowID: 2, SchemaVersion: sv}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.run(); err != nil {
		t.Fatal(err)
	}
	if f.hasResponse("old") {
		t.Error("covered old response kept")
	}
}

func TestAdvanceExportMarkNeverMovesBack(t *testing.T) {
	db := filepath.Join(t.TempDir(), "dp.db")
	later := time.Now().UTC().Truncate(time.Second)
	if err := advanceExportMark(db, exportMark{Until: later, MaxRowID: 9}); err != nil {
		t.Fatal(err)
	}
	if err := advanceExportMark(db, exportMark{Until: later.Add(-time.Hour), MaxRowID: 3}); err != nil {
		t.Fatal(err)
	}
	m, ok, err := readExportMark(db)
	if err != nil || !ok || !m.Until.Equal(later) || m.MaxRowID != 9 {
		t.Errorf("mark = %+v, %v, %v", m, ok, err)
	}
}

// A dry run opens the store read-only: on a read-only copy it succeeds and
// leaves the file byte for byte as it was.
func TestPruneDryRunLeavesReadOnlyCopyUntouched(t *testing.T) {
	f := newPruneFixture(t)
	if err := os.Chmod(f.db, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(f.db, 0o644) }) //nolint:errcheck // cleanup
	before, err := os.ReadFile(f.db)
	if err != nil {
		t.Fatal(err)
	}
	f.writeConfig("response_retention_days = 30\n")
	out, err := f.run("--dry-run")
	if err != nil {
		t.Fatalf("dry run on a read-only copy: %v", err)
	}
	if !strings.Contains(out, "Would drop") || !strings.Contains(out, "1 invocations") {
		t.Errorf("dry run output = %q", out)
	}
	after, err := os.ReadFile(f.db)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("dry run changed the database file")
	}
	entries, err := os.ReadDir(filepath.Dir(f.db))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "dp.db-") {
			t.Errorf("dry run left %s", e.Name())
		}
	}
}

// A dry run never creates a missing database; it says so.
func TestPruneDryRunMissingDatabase(t *testing.T) {
	f := newPruneFixture(t)
	f.db = filepath.Join(filepath.Dir(f.db), "absent", "dp.db")
	f.writeConfig("response_retention_days = 30\n")
	_, err := f.run("--dry-run")
	if err == nil || !strings.Contains(err.Error(), "does not create") {
		t.Fatalf("dry run on a missing database: %v; want a clear error", err)
	}
	if _, err := os.Stat(filepath.Dir(f.db)); !os.IsNotExist(err) {
		t.Errorf("dry run created %s", filepath.Dir(f.db))
	}
}

// A retention too long for a time.Duration once gave a cutoff in the future,
// which dropped every response. It is refused, from the flag and the setting.
func TestPruneRefusesRetentionPastLimit(t *testing.T) {
	for _, days := range []int{config.MaxResponseRetentionDays + 1, 106751, 106752, 200000, math.MaxInt} {
		n := strconv.Itoa(days)
		t.Run(n, func(t *testing.T) {
			f := newPruneFixture(t)
			check := func(from string, args ...string) {
				t.Helper()
				_, err := f.run(args...)
				if err == nil || !strings.Contains(err.Error(), from) || !strings.Contains(err.Error(), "36500") {
					t.Errorf("%v: %v; want a refusal that names %s and the limit", args, err, from)
				}
				if !f.hasResponse("old") || !f.hasResponse("new") {
					t.Fatalf("%v dropped text", args)
				}
			}
			check("--days", "--days", n)
			check("--days", "--days", n, "--dry-run")
			f.writeConfig("response_retention_days = " + n + "\n")
			check("response_retention_days")
			check("response_retention_days", "--vacuum")
			// A valid --days overrides the unusable setting.
			if _, err := f.run("--days", "30"); err != nil || f.hasResponse("old") || !f.hasResponse("new") {
				t.Errorf("--days 30 over the setting: %v", err)
			}
		})
	}
}

// A negative --days is refused, not taken as "use the setting".
func TestPruneRefusesNegativeDays(t *testing.T) {
	for _, n := range []string{"-1", "-5", strconv.Itoa(math.MinInt)} {
		f := newPruneFixture(t)
		f.writeConfig("response_retention_days = 30\n")
		if _, err := f.run("--days=" + n); err == nil || !strings.Contains(err.Error(), "--days is "+n) {
			t.Errorf("--days=%s: %v; want a refusal", n, err)
		}
		f.writeConfig("response_retention_days = " + n + "\n")
		if _, err := f.run(); err == nil || !strings.Contains(err.Error(), "response_retention_days") {
			t.Errorf("response_retention_days = %s: %v; want a refusal", n, err)
		}
		if !f.hasResponse("old") {
			t.Fatalf("%s days dropped text", n)
		}
	}
}

func TestPruneAtRetentionLimitKeepsText(t *testing.T) {
	f := newPruneFixture(t)
	if _, err := f.run("--days", strconv.Itoa(config.MaxResponseRetentionDays)); err != nil {
		t.Fatal(err)
	}
	if !f.hasResponse("old") || !f.hasResponse("new") {
		t.Error("a 100-year retention dropped text")
	}
}

func TestPruneCutoff(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	for _, days := range []int{1, 30, 365, config.MaxResponseRetentionDays} {
		got, err := pruneCutoff(now, days)
		if want := now.Add(-time.Duration(days) * 24 * time.Hour); err != nil || !got.Equal(want) {
			t.Errorf("%d days: %v, %v; want %v", days, got, err, want)
		}
	}
	for _, days := range []int{math.MinInt, -1, 0, 106751, 106752, 200000, math.MaxInt} {
		if got, err := pruneCutoff(now, days); err == nil {
			t.Errorf("%d days accepted: cutoff %v", days, got)
		}
	}
}

const entityUseOn = "response_retention_days = 30\n[entity_use]\nenabled = true\nread_tools = [\"mcp__fictional__*\"]\n"

// recordLate adds a 60-day-old invocation, as a spooled or ingested call can.
func (f *pruneFixture) recordLate() {
	f.t.Helper()
	s, err := store.New(f.db)
	if err != nil {
		f.t.Fatal(err)
	}
	defer s.Close()
	if err := s.RecordInvocation(context.Background(), model.Invocation{ID: "late", Source: "claude-code", ToolName: "mcp__fictional__lookup",
		Timestamp: time.Now().Add(-60 * 24 * time.Hour), Metadata: []byte(`{"tool_response":"late private text"}`)}); err != nil {
		f.t.Fatal(err)
	}
}

// renumber moves "late" from rowid 3 to rowid 2, inside the range an export
// that saw two rows covers. VACUUM may do this to a table without an INTEGER
// PRIMARY KEY; the SQLite in use may not, so the test does it.
func (f *pruneFixture) renumber() {
	f.t.Helper()
	f.exec(`DELETE FROM invocations WHERE id = 'new'`, `UPDATE invocations SET rowid = 2 WHERE id = 'late'`)
	if m := f.exportMark(); m.MaxRowID != 2 {
		f.t.Fatalf("max rowid %d after renumbering, want 2", m.MaxRowID)
	}
}

// After --vacuum the mark is gone: a row the export never read keeps its text
// although it now has a covered number, until a new export has run.
func TestPruneVacuumNeedsFreshExport(t *testing.T) {
	f := newPruneFixture(t)
	f.writeConfig(entityUseOn)
	if err := advanceExportMark(f.db, f.exportMark()); err != nil {
		t.Fatal(err)
	}
	f.recordLate()
	if _, err := f.run("--dry-run", "--vacuum"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := readExportMark(f.db); err != nil || !ok {
		t.Fatalf("a dry run removed the export mark: %v", err)
	}
	if _, err := f.run("--vacuum"); err != nil {
		t.Fatal(err)
	}
	if f.hasResponse("old") || !f.hasResponse("late") {
		t.Fatal("prune before the vacuum must drop the covered row only")
	}
	if _, ok, err := readExportMark(f.db); err != nil || ok {
		t.Fatalf("export mark after a vacuum: %v, %v; want none", ok, err)
	}
	f.renumber()
	if _, err := f.run(); err == nil || !strings.Contains(err.Error(), "run dp entity-use first") {
		t.Fatalf("prune after a vacuum: %v; want a refusal", err)
	}
	if !f.hasResponse("late") {
		t.Fatal("prune dropped a row no export had read")
	}

	if err := advanceExportMark(f.db, f.exportMark()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.run(); err != nil {
		t.Fatal(err)
	}
	if f.hasResponse("late") {
		t.Error("prune after a fresh export kept a covered old response")
	}
}

// An export that started before a VACUUM and finished after it, or a VACUUM
// by another program, leaves a mark with old row numbers. It vouches for
// nothing, and a fresh export replaces it even with an earlier time.
func TestPruneRefusesMarkFromBeforeVacuum(t *testing.T) {
	f := newPruneFixture(t)
	f.writeConfig(entityUseOn)
	stale := f.exportMark()
	stale.Until = stale.Until.Add(time.Hour)
	f.recordLate()
	f.exec(`VACUUM`)
	f.renumber()
	if err := advanceExportMark(f.db, stale); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"--dry-run"}} {
		if _, err := f.run(args...); !errors.Is(err, store.ErrRowsRenumbered) {
			t.Fatalf("prune %v with a mark from before the vacuum: %v", args, err)
		}
	}
	if !f.hasResponse("old") || !f.hasResponse("late") {
		t.Fatal("refused prune dropped text")
	}
	if err := advanceExportMark(f.db, f.exportMark()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.run(); err != nil {
		t.Fatal(err)
	}
	if f.hasResponse("old") || f.hasResponse("late") {
		t.Error("prune after a fresh export kept covered old responses")
	}
}

// A mark an older release wrote has no schema version and vouches for no row.
func TestPruneRefusesMarkWithoutSchemaVersion(t *testing.T) {
	f := newPruneFixture(t)
	f.writeConfig(entityUseOn)
	mark := `{"until":"` + time.Now().UTC().Format(time.RFC3339Nano) + `","max_rowid":2}`
	if err := os.WriteFile(exportMarkPath(f.db), []byte(mark), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.run(); err == nil || !strings.Contains(err.Error(), "run dp entity-use again") {
		t.Fatalf("prune with an old mark: %v; want a refusal", err)
	}
	if !f.hasResponse("old") {
		t.Fatal("refused prune dropped text")
	}

	// One ordinary export writes a good mark over it, and the prune runs.
	f.export()
	if m, ok, err := readExportMark(f.db); err != nil || !ok || m.SchemaVersion == 0 || m.MaxRowID != 2 {
		t.Fatalf("mark after a fresh export = %+v, %v, %v", m, ok, err)
	}
	if _, err := f.run(); err != nil {
		t.Fatalf("prune after a fresh export: %v", err)
	}
	if f.hasResponse("old") || !f.hasResponse("new") {
		t.Error("prune after a fresh export must drop the old response only")
	}
}

// After --vacuum, one run of dp entity-use is enough for the next prune.
func TestPruneAfterVacuumAndExportCommand(t *testing.T) {
	f := newPruneFixture(t)
	f.writeConfig(entityUseOn)
	f.export()
	if _, err := f.run("--vacuum"); err != nil {
		t.Fatal(err)
	}
	f.recordLate()
	if _, err := f.run(); err == nil {
		t.Fatal("prune after a vacuum ran without a new export")
	}
	f.export()
	if _, err := f.run(); err != nil {
		t.Fatal(err)
	}
	if f.hasResponse("late") || !f.hasResponse("new") {
		t.Error("prune after a fresh export must drop the late old response only")
	}
}

// When the mark cannot be removed, the database is not vacuumed.
func TestPruneVacuumStopsWhenMarkStays(t *testing.T) {
	f := newPruneFixture(t)
	// A directory that is not empty cannot be removed as a file.
	if err := os.MkdirAll(filepath.Join(exportMarkPath(f.db), "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := f.schemaVersion()
	if _, err := f.run("--vacuum"); err == nil || !strings.Contains(err.Error(), "not vacuumed") {
		t.Fatalf("vacuum with a mark that stays: %v; want a refusal", err)
	}
	if after := f.schemaVersion(); after != before {
		t.Errorf("schema version %d -> %d: the database was vacuumed", before, after)
	}
}
