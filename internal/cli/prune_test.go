package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		{ID: "old", Source: "claude-code", ToolName: "mcp__quipu__quipu_ask", Timestamp: time.Now().Add(-60 * 24 * time.Hour), Metadata: []byte(`{"tool_response":"old private text"}`)},
		{ID: "new", Source: "claude-code", ToolName: "mcp__quipu__quipu_ask", Timestamp: time.Now(), Metadata: []byte(`{"tool_response":"new private text"}`)},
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
	f.writeConfig("response_retention_days = 30\n[entity_use]\nenabled = true\nread_tools = [\"mcp__*quipu*\"]\n")

	_, err := f.run()
	if err == nil || !strings.Contains(err.Error(), "has not run") {
		t.Fatalf("prune before any export: %v", err)
	}
	if !f.hasResponse("old") {
		t.Fatal("refused prune dropped text")
	}

	// An export that read only up to 45 days ago does not cover a 30-day cutoff.
	if err := advanceExportMark(f.db, exportMark{Until: time.Now().Add(-45 * 24 * time.Hour), MaxRowID: 2}); err != nil {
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
	if err := advanceExportMark(f.db, exportMark{Until: time.Now(), MaxRowID: 0}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.run(); err != nil {
		t.Fatal(err)
	}
	if !f.hasResponse("old") {
		t.Fatal("prune dropped a row the export had not read")
	}

	if err := advanceExportMark(f.db, exportMark{Until: time.Now().Add(time.Second), MaxRowID: 2}); err != nil {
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
