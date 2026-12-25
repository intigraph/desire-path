package ingest

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
)

func metadataOf(t *testing.T, s store.Store, tool string) map[string]json.RawMessage {
	t.Helper()
	invs, err := s.ListInvocations(context.Background(), store.InvocationOpts{ToolName: tool})
	if err != nil || len(invs) != 1 {
		t.Fatalf("ListInvocations(%s) = %d rows, %v", tool, len(invs), err)
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(invs[0].Metadata, &meta); err != nil {
		t.Fatalf("metadata: %v", err)
	}
	return meta
}

func TestReadEvidenceRecordsJobAttribution(t *testing.T) {
	t.Setenv("SHANTY_AGENT", "eph-task-abc123")
	t.Setenv("SHANTY_TASK", "eph-task-aegis-x1.2")
	s := newTestStore(t)
	raw := `{"tool_name":"Edit","session_id":"s1","tool_input":{"file_path":"/x","old_string":"a","new_string":"b"},"tool_response":"ok","hook_event_name":"PostToolUse"}`
	if _, err := Ingest(context.Background(), s, []byte(raw), "claude-code"); err != nil {
		t.Fatal(err)
	}
	meta := metadataOf(t, s, "Edit")
	if got := string(meta["shanty_agent"]); got != `"eph-task-abc123"` {
		t.Errorf("shanty_agent = %s", got)
	}
	if got := string(meta["shanty_task"]); got != `"eph-task-aegis-x1.2"` {
		t.Errorf("shanty_task = %s", got)
	}
	if _, ok := meta["tool_input"]; ok {
		t.Error("an Edit is not a read: its input must still be dropped")
	}
}

func TestReadEvidenceWithoutJobAddsNothing(t *testing.T) {
	s := newTestStore(t)
	raw := `{"tool_name":"Edit","session_id":"s1","tool_input":{"file_path":"/x"},"tool_response":"ok"}`
	if _, err := Ingest(context.Background(), s, []byte(raw), "claude-code"); err != nil {
		t.Fatal(err)
	}
	meta := metadataOf(t, s, "Edit")
	for _, key := range []string{"shanty_agent", "shanty_task", "tool_input"} {
		if _, ok := meta[key]; ok {
			t.Errorf("unexpected %s", key)
		}
	}
}

func TestReadEvidenceDropsImplausibleAttribution(t *testing.T) {
	t.Setenv("SHANTY_AGENT", strings.Repeat("x", 201))
	if got := boundedEnv("SHANTY_AGENT"); got != "" {
		t.Errorf("boundedEnv kept a %d-byte value", len(got))
	}
}

func TestReadEvidenceKeepsQuipuAndReadCommandInputs(t *testing.T) {
	cases := []struct {
		name, raw, tool string
		keep            bool
	}{
		{"quipu mcp", `{"tool_name":"mcp__quipu__quipu_search","session_id":"s","tool_input":{"query":"desire path"},"tool_response":[{"type":"text","text":"r"}]}`, "mcp__quipu__quipu_search", true},
		{"homelab quipu mcp", `{"tool_name":"mcp__homelab__quipu_ask","session_id":"s","tool_input":{"name":"q"},"tool_response":"r"}`, "mcp__homelab__quipu_ask", true},
		{"sd show", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"sd show aegis-x1"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", true},
		{"st-context in pipe", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"st-context aegis-x1 | head"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", true},
		{"git is not a read", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"git status"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
		{"other mcp", `{"tool_name":"mcp__forgejo__get_me","session_id":"s","tool_input":{"x":1},"tool_response":"r"}`, "mcp__forgejo__get_me", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			if _, err := Ingest(context.Background(), s, []byte(tc.raw), "claude-code"); err != nil {
				t.Fatal(err)
			}
			_, kept := metadataOf(t, s, tc.tool)["tool_input"]
			if kept != tc.keep {
				t.Errorf("tool_input kept = %v, want %v", kept, tc.keep)
			}
		})
	}
}

func TestReadEvidenceRedactsCredentialsInKeptInput(t *testing.T) {
	s := newTestStore(t)
	cmd := `curl -s -H 'Authorization: Bearer sekrit-1' -H "X-Quipu-Token: sekrit-2" -u alice:sekrit-3 "$QUIPU_SERVER/search?q=dp&token=sekrit-4" -d '{"query":"desire path"}'`
	in, _ := json.Marshal(map[string]any{"command": cmd, "api_token": "sekrit-5"})
	payload, _ := json.Marshal(map[string]any{"tool_name": "Bash", "session_id": "s", "tool_input": json.RawMessage(in), "tool_response": map[string]string{"stdout": "r"}})
	if _, err := Ingest(context.Background(), s, payload, "claude-code"); err != nil {
		t.Fatal(err)
	}
	kept := string(metadataOf(t, s, "Bash")["tool_input"])
	if strings.Contains(kept, "sekrit") {
		t.Errorf("credential survived in kept input: %s", kept)
	}
	for _, want := range []string{"/search?q=dp", "desire path", "curl -s"} {
		if !strings.Contains(kept, want) {
			t.Errorf("redaction removed the read target %q: %s", want, kept)
		}
	}
}

func TestReadEvidenceOmitsOversizeInput(t *testing.T) {
	big := strings.Repeat("a", maxReadInputBytes+1)
	in, _ := json.Marshal(map[string]string{"query": big})
	f := readEvidence(&source.Fields{ToolName: "mcp__quipu__quipu_query", ToolInput: in})
	if _, ok := f.Extra["tool_input"]; ok {
		t.Error("oversize input stored")
	}
	if got := string(f.Extra["tool_input_omitted"]); got != `"oversize"` {
		t.Errorf("tool_input_omitted = %s", got)
	}
}

func TestIsQuipuTool(t *testing.T) {
	for name, want := range map[string]bool{
		"mcp__quipu__quipu_query":   true,
		"mcp__homelab__quipu_ask":   true,
		"mcp__claude_ai_quipu__ask": true,
		"quipu_query":               false,
		"mcp__forgejo__get_me":      false,
	} {
		if got := IsQuipuTool(name); got != want {
			t.Errorf("IsQuipuTool(%q) = %v", name, got)
		}
	}
}

func newTestStore(t *testing.T) store.Store {
	t.Helper()
	s, err := store.New(filepath.Join(t.TempDir(), "dp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
