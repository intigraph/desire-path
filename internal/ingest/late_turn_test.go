package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
)

var lineAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func appendLine(t *testing.T, path, kind, content string) {
	t.Helper()
	lineAt = lineAt.Add(time.Second)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintf(f, `{"type":%q,"sessionId":"s1","timestamp":%q,"message":{"role":%q,"content":%s}}`+"\n",
		kind, lineAt.Format(time.RFC3339), kind, content)
}

func toolLine(t *testing.T, path, id string) {
	t.Helper()
	appendLine(t, path, "assistant", fmt.Sprintf(`[{"type":"tool_use","id":%q,"name":"Read","input":{}}]`, id))
}

func ingestCall(t *testing.T, s store.Store, path, id string) model.Invocation {
	t.Helper()
	p, _ := json.Marshal(path)
	u, _ := json.Marshal(id)
	inv, err := IngestFields(context.Background(), s, &source.Fields{ToolName: "Read", InstanceID: "s1",
		Extra: map[string]json.RawMessage{"transcript_path": p, "tool_use_id": u}}, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func turnOf(t *testing.T, s store.Store, id string) string {
	t.Helper()
	rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID == id {
			return fmt.Sprintf("%s seq=%d len=%d", r.TurnID, r.TurnSequence, r.TurnLength)
		}
	}
	t.Fatalf("row %s is gone", id)
	return ""
}

func TestALateTranscriptLineFillsTheEarlierRow(t *testing.T) {
	dir := t.TempDir()
	s, err := store.New(filepath.Join(dir, "dp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	path := filepath.Join(dir, "session.jsonl")
	appendLine(t, path, "user", `"go"`)

	// Both hooks run before the agent writes either call to its transcript.
	first := ingestCall(t, s, path, "toolu_1")
	second := ingestCall(t, s, path, "toolu_2")
	for _, inv := range []model.Invocation{first, second} {
		if got := turnOf(t, s, inv.ID); got != " seq=0 len=0" {
			t.Fatalf("turn before the transcript has the call: %q", got)
		}
	}

	// The next call finds the lines and fills in both, with its own.
	for _, id := range []string{"toolu_1", "toolu_2", "toolu_3"} {
		toolLine(t, path, id)
	}
	third := ingestCall(t, s, path, "toolu_3")
	for i, inv := range []model.Invocation{first, second, third} {
		if got, want := turnOf(t, s, inv.ID), fmt.Sprintf("s1:0 seq=%d len=3", i); got != want {
			t.Errorf("call %d: got %q, want %q", i+1, got, want)
		}
	}

	// Settled rows are forgotten, so a later call leaves them alone.
	toolLine(t, path, "toolu_4")
	ingestCall(t, s, path, "toolu_4")
	if got := turnOf(t, s, first.ID); got != "s1:0 seq=0 len=3" {
		t.Errorf("a settled row changed: %q", got)
	}
}
