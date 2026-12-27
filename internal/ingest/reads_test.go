package ingest

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/readuse"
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

// useTestReads installs a synthetic deployment's classifier for one test.
func useTestReads(t *testing.T) {
	t.Helper()
	c, err := readuse.New(&config.EntityUse{
		AgentEnv:     "JOB_AGENT",
		TaskEnv:      "JOB_TASK",
		ReadTools:    []string{"mcp__*quipu*"},
		WriteTools:   []string{"*import*", "*episode*", "*share*", "*knot*"},
		ReadCommands: []string{"readprog show", "curl"},
		ReadPaths:    []string{"/search"},
	})
	if err != nil {
		t.Fatal(err)
	}
	SetReadUse(c)
	t.Cleanup(func() { SetReadUse(nil) })
}

func TestReadEvidenceRecordsJobAttribution(t *testing.T) {
	useTestReads(t)
	t.Setenv("JOB_AGENT", "job-abc123")
	t.Setenv("JOB_TASK", "job-proj-x1.2")
	s := newTestStore(t)
	raw := `{"tool_name":"Edit","session_id":"s1","tool_input":{"file_path":"/x","old_string":"a","new_string":"b"},"tool_response":"ok","hook_event_name":"PostToolUse"}`
	if _, err := Ingest(context.Background(), s, []byte(raw), "claude-code"); err != nil {
		t.Fatal(err)
	}
	meta := metadataOf(t, s, "Edit")
	if got := string(meta["job_agent"]); got != `"job-abc123"` {
		t.Errorf("job_agent = %s", got)
	}
	if got := string(meta["job_task"]); got != `"job-proj-x1.2"` {
		t.Errorf("job_task = %s", got)
	}
	if _, ok := meta["tool_input"]; ok {
		t.Error("an Edit is not a read: its input must still be dropped")
	}
}

func TestReadEvidenceDefaultsAreNeutral(t *testing.T) {
	t.Setenv("DP_AGENT", "a1")
	t.Setenv("DP_TASK", "t1")
	t.Setenv("JOB_AGENT", "ignored")
	s := newTestStore(t)
	raw := `{"tool_name":"mcp__quipu__quipu_search","session_id":"s1","tool_input":{"query":"q"},"tool_response":"ok"}`
	if _, err := Ingest(context.Background(), s, []byte(raw), "claude-code"); err != nil {
		t.Fatal(err)
	}
	meta := metadataOf(t, s, "mcp__quipu__quipu_search")
	if string(meta["job_agent"]) != `"a1"` || string(meta["job_task"]) != `"t1"` {
		t.Errorf("default attribution = %s, %s", meta["job_agent"], meta["job_task"])
	}
	if _, ok := meta["tool_input"]; ok {
		t.Error("with no read tools configured, no input is kept")
	}
}

func TestReadEvidenceWithoutJobAddsNothing(t *testing.T) {
	useTestReads(t)
	s := newTestStore(t)
	raw := `{"tool_name":"Edit","session_id":"s1","tool_input":{"file_path":"/x"},"tool_response":"ok"}`
	if _, err := Ingest(context.Background(), s, []byte(raw), "claude-code"); err != nil {
		t.Fatal(err)
	}
	meta := metadataOf(t, s, "Edit")
	for _, key := range []string{"job_agent", "job_task", "tool_input"} {
		if _, ok := meta[key]; ok {
			t.Errorf("unexpected %s", key)
		}
	}
}

func TestReadEvidenceDropsImplausibleAttribution(t *testing.T) {
	useTestReads(t)
	t.Setenv("JOB_AGENT", strings.Repeat("x", 201))
	if agent, _ := reads.Attribution(); agent != "" {
		t.Errorf("attribution kept a %d-byte value", len(agent))
	}
}

func TestReadEvidenceKeepsQuipuAndReadCommandInputs(t *testing.T) {
	useTestReads(t)
	cases := []struct {
		name, raw, tool string
		keep            bool
	}{
		{"quipu mcp", `{"tool_name":"mcp__quipu__quipu_search","session_id":"s","tool_input":{"query":"desire path"},"tool_response":[{"type":"text","text":"r"}]}`, "mcp__quipu__quipu_search", true},
		{"homelab quipu mcp", `{"tool_name":"mcp__homelab__quipu_ask","session_id":"s","tool_input":{"name":"q"},"tool_response":"r"}`, "mcp__homelab__quipu_ask", true},
		{"read program", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"readprog show proj-x1"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", true},
		{"read program piped to a pure filter", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"readprog show proj-x1 | head"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", true},
		{"read program piped to tee", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"readprog show proj-x1 | tee f"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
		{"read program piped to grep -r", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"readprog show proj-x1 | grep -r x ."},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
		{"read beside a script", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"bash script.sh; readprog show proj-x1"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
		{"read beside a heredoc", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"cat <<EOF > f\nx\nEOF\nreadprog show proj-x1"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
		{"curl get with a body", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"curl -X GET \"$QUIPU_SERVER/search\" -d x"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
		{"two reads in one call", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"readprog show proj-x1 && readprog show proj-x2"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", true},
		{"quipu import is a write", `{"tool_name":"mcp__quipu__quipu_import","session_id":"s","tool_input":{"turtle":"<a> <b> <c> ."},"tool_response":"ok"}`, "mcp__quipu__quipu_import", false},
		{"quipu episode is a write", `{"tool_name":"mcp__homelab__quipu_episode","session_id":"s","tool_input":{"name":"e"},"tool_response":"ok"}`, "mcp__homelab__quipu_episode", false},
		{"quipu share is a write", `{"tool_name":"mcp__quipu__quipu_share","session_id":"s","tool_input":{"x":1},"tool_response":"ok"}`, "mcp__quipu__quipu_share", false},
		{"read program write subcommand", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"readprog create --title t"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
		{"read then write in one call", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"readprog show proj-x1 && readprog comment proj-x1 done"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
		{"curl post to a write path", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"curl -X POST \"$QUIPU_SERVER/import\" -d @f.ttl"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
		{"curl post to a read path", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"curl -s \"$QUIPU_SERVER/search\" -d '{\"query\":\"dp\"}'"},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", true},
		{"curl combined short delete", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"curl -sX DELETE \"$QUIPU_SERVER/entity/x\""},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
		{"curl combined short body to a write path", `{"tool_name":"Bash","session_id":"s","tool_input":{"command":"curl -sd {} \"$QUIPU_SERVER/import\""},"tool_response":{"stdout":"r","stderr":""}}`, "Bash", false},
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
	useTestReads(t)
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

// Every form the docs name, with synthetic values. Each case must lose its
// secret and keep the read target.
func TestRedactInputForms(t *testing.T) {
	cases := map[string]string{
		"single-quoted form param":  `curl -d 'password=sekrit' "$S/search?q=dp"`,
		"double-quoted form param":  `curl -d "token=sekrit" "$S/search?q=dp"`,
		"form param after &":        `curl -d 'q=dp&api_key=sekrit' "$S/search?q=dp"`,
		"urlencode form param":      `curl --data-urlencode secret=sekrit "$S/search?q=dp"`,
		"private-token header":      `curl -H 'PRIVATE-TOKEN: sekrit' "$S/search?q=dp"`,
		"private-token header bare": `curl -H PRIVATE-TOKEN:sekrit "$S/search?q=dp"`,
		"oauth2 bearer":             `curl --oauth2-bearer sekrit "$S/search?q=dp"`,
		"oauth2 bearer equals":      `curl --oauth2-bearer=sekrit "$S/search?q=dp"`,
		"cookie flag":               `curl -b 'session=sekrit; other=sekrit2' "$S/search?q=dp"`,
		"cookie long flag":          `curl --cookie session=sekrit "$S/search?q=dp"`,
		"cookie header two values":  `curl -H 'Cookie: a=sekrit; b=sekrit2' "$S/search?q=dp"`,
		"user flag":                 `curl -u alice:sekrit "$S/search?q=dp"`,
		"query token":               `curl "$S/search?q=dp&access_token=sekrit"`,
		"x token header":            `curl -H "X-Quipu-Token: sekrit" "$S/search?q=dp"`,
		"authorization bearer":      `curl -H 'Authorization: Bearer sekrit' "$S/search?q=dp"`,
		"json token in body":        `curl "$S/search?q=dp" -d '{"query":"x","token":"sekrit"}'`,
		"json authorization":        `curl "$S/search?q=dp" -d '{"authorization": "Bearer sekrit"}'`,
		"escaped json in body":      `curl "$S/search?q=dp" -d "{\"api_key\":\"sekrit\"}"`,
		"json private_key in body":  `curl "$S/search?q=dp" --json '{"private_key":"sekrit"}'`,
		"url userinfo":              `curl "https://alice:sekrit@quipu.test/search?q=dp"`,
	}
	for name, cmd := range cases {
		t.Run(name, func(t *testing.T) {
			in, _ := json.Marshal(map[string]string{"command": cmd})
			out := string(redactInput(in))
			if strings.Contains(out, "sekrit") {
				t.Errorf("secret survived: %s", out)
			}
			if !strings.Contains(out, "/search?q=dp") {
				t.Errorf("read target lost: %s", out)
			}
		})
	}
}

func TestRedactInputSecretJSONKeys(t *testing.T) {
	in := json.RawMessage(`{"query":"desire path","private_key":"sekrit","secretKey":"sekrit","apiKey":"sekrit","nested":{"passwd":"sekrit"}}`)
	out := string(redactInput(in))
	if strings.Contains(out, "sekrit") {
		t.Errorf("secret survived: %s", out)
	}
	if !strings.Contains(out, "desire path") {
		t.Errorf("read target lost: %s", out)
	}
}

func TestReadEvidenceSkipsInputForRemoteStore(t *testing.T) {
	useTestReads(t)
	in := json.RawMessage(`{"query":"desire path"}`)
	f := readEvidence(&source.Fields{ToolName: "mcp__quipu__quipu_query", ToolInput: in}, false)
	if _, ok := f.Extra["tool_input"]; ok {
		t.Error("input kept for a remote store")
	}
	if f = readEvidence(&source.Fields{ToolName: "mcp__quipu__quipu_query", ToolInput: in}, true); f.Extra["tool_input"] == nil {
		t.Error("input dropped for a local store")
	}
}

func TestReadEvidenceOmitsOversizeInput(t *testing.T) {
	useTestReads(t)
	big := strings.Repeat("a", maxReadInputBytes+1)
	in, _ := json.Marshal(map[string]string{"query": big})
	f := readEvidence(&source.Fields{ToolName: "mcp__quipu__quipu_query", ToolInput: in}, true)
	if _, ok := f.Extra["tool_input"]; ok {
		t.Error("oversize input stored")
	}
	if got := string(f.Extra["tool_input_omitted"]); got != `"oversize"` {
		t.Errorf("tool_input_omitted = %s", got)
	}
}

func TestReadToolGlobs(t *testing.T) {
	useTestReads(t)
	for name, want := range map[string]bool{
		"mcp__quipu__quipu_query":   true,
		"mcp__homelab__quipu_ask":   true,
		"mcp__claude_ai_quipu__ask": true,
		"mcp__quipu__quipu_import":  false,
		"quipu_query":               false,
		"mcp__forgejo__get_me":      false,
	} {
		if got := reads.IsReadTool(name); got != want {
			t.Errorf("IsReadTool(%q) = %v", name, got)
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
