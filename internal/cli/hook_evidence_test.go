package cli

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/store"
)

// claudeIngestEvidence is the evidence command of the claude PostToolUse
// `dp ingest` hook: the one st's hook check runs under a short timeout.
func claudeIngestEvidence(t *testing.T) string {
	t.Helper()
	hooks, _ := HookBundle()["hooks"].([]any)
	for _, raw := range hooks {
		h, _ := raw.(map[string]any)
		if h["event"] != "PostToolUse" || h["command"] != "dp ingest --source claude-code" {
			continue
		}
		ev, _ := h["evidence"].(map[string]any)
		cmd, _ := ev["command"].(string)
		if strings.Contains(cmd, "sqlite3") {
			return cmd
		}
	}
	t.Fatal("no sqlite evidence command for the claude ingest hook")
	return ""
}

// The evidence must read the newest claude-code row from the timestamp
// index. max(timestamp) filtered by source walks every claude-code row
// through the source index and fetches each table row: hundreds of
// thousands of random reads on a large store, which a cold page cache turns
// into a check timeout ("cannot tell") on a host whose hooks are firing.
func TestClaudeIngestEvidenceReadsTheTimestampIndex(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	home := t.TempDir()
	dbPath := filepath.Join(home, ".dp", "desires.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	newest := time.Date(2026, 12, 11, 22, 37, 9, 0, time.UTC)
	rows := []model.Invocation{
		{ID: "a", Source: "claude-code", ToolName: "Bash", Timestamp: newest.Add(-time.Hour)},
		{ID: "b", Source: "claude-code", ToolName: "Bash", Timestamp: newest},
		// A newer row from another source must not be reported.
		{ID: "c", Source: "codex", ToolName: "Bash", Timestamp: newest.Add(time.Hour)},
	}
	for _, inv := range rows {
		if err := s.RecordInvocation(ctx, inv); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()

	cmd := exec.Command("bash", "-c", claudeIngestEvidence(t))
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("evidence failed: %v", err)
	}
	got, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil || got != newest.Unix() {
		t.Fatalf("evidence = %q, want %d", out, newest.Unix())
	}

	// The query plan must walk idx_invocations_timestamp, not the source index.
	query := extractEvidenceQuery(t, claudeIngestEvidence(t))
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	plan, err := db.Query("EXPLAIN QUERY PLAN " + query)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	var steps []string
	for plan.Next() {
		var id, parent, notused int
		var detail string
		if err := plan.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, detail)
	}
	joined := strings.Join(steps, "; ")
	if !strings.Contains(joined, "idx_invocations_timestamp") || strings.Contains(joined, "idx_invocations_source") {
		t.Fatalf("evidence plan = %s, want a walk of idx_invocations_timestamp", joined)
	}
}

// extractEvidenceQuery pulls the SQL string out of the python one-liner.
func extractEvidenceQuery(t *testing.T, cmd string) string {
	t.Helper()
	start := strings.Index(cmd, `c.execute("`)
	if start < 0 {
		t.Fatal("evidence has no c.execute(\"...\")")
	}
	rest := cmd[start+len(`c.execute("`):]
	end := strings.Index(rest, `")`)
	if end < 0 {
		t.Fatal("unterminated evidence query")
	}
	// The bundle quotes ' as '"'"' for the outer shell single quotes.
	return strings.ReplaceAll(rest[:end], `'"'"'`, `'`)
}
