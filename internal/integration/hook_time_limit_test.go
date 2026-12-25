//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// hookProcessMargin is the slack a whole dp process may take past its hook
// time limit: process start before dp's clock, the miss count's own cap,
// and scheduling noise on a loaded machine.
const hookProcessMargin = 500 * time.Millisecond

func slowRemote(t *testing.T) string {
	t.Helper()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-time.After(10 * time.Second):
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	return srv.URL
}

type hookMissJSON struct {
	TotalDesires int `json:"total_desires"`
	HookMisses   struct {
		Total    int            `json:"total"`
		ByReason map[string]int `json:"by_reason"`
		BySource map[string]int `json:"by_source"`
	} `json:"hook_misses"`
}

func (e *dpEnv) hookMisses() hookMissJSON {
	e.t.Helper()
	e.writeConfig("") // local store again, so stats itself is not slow
	out, _ := e.mustRun(nil, "stats", "--json")
	var st hookMissJSON
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		e.t.Fatalf("stats --json: %v\n%s", err, out)
	}
	return st
}

func claudeHookPayload(t *testing.T) []byte {
	t.Helper()
	b, _ := json.Marshal(map[string]interface{}{
		"session_id": "s1", "cwd": "/work", "hook_event_name": "PostToolUseFailure",
		"tool_name": "read_file", "tool_input": map[string]string{"path": "x"}, "error": "no such tool",
	})
	return b
}

func codexHookPayload(t *testing.T, dir string) []byte {
	t.Helper()
	b, _ := json.Marshal(map[string]interface{}{
		"session_id": "c1", "turn_id": "t1", "cwd": "/work", "hook_event_name": "PostToolUse",
		"transcript_path": filepath.Join(dir, "rollout-2026-12-24T19-54-36-c1.jsonl"),
		"tool_name":       "Bash", "tool_input": map[string]string{"command": "true"}, "tool_response": "", "tool_use_id": "call-1",
	})
	return b
}

// The Claude Code hook against a store that never answers: the whole dp
// process ends within the default 1 s limit, exits 0 with nothing on stdout,
// and the miss is counted in dp stats.
func TestHookTimeLimitClaudeSlowRemote(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("store_mode = \"remote\"\nremote_url = \"" + slowRemote(t) + "\"\n")

	started := time.Now()
	out, stderr, err := e.run(claudeHookPayload(t), "ingest", "--source", "claude-code")
	took := time.Since(started)
	if err != nil || out != "" {
		t.Fatalf("hook must exit 0 with no stdout: err=%v stdout=%q stderr=%q", err, out, stderr)
	}
	if took > time.Second+hookProcessMargin {
		t.Fatalf("hook held the call for %v", took)
	}
	st := e.hookMisses()
	if st.HookMisses.Total != 1 || st.HookMisses.ByReason["timeout"] != 1 || st.HookMisses.BySource["claude-code"] != 1 {
		t.Fatalf("hook_misses = %+v", st.HookMisses)
	}
}

// The Codex per-call hook, with the limit set in config below the default.
func TestHookTimeLimitCodexSlowRemoteConfigured(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("hook_time_limit = \"400ms\"\nstore_mode = \"remote\"\nremote_url = \"" + slowRemote(t) + "\"\n")

	started := time.Now()
	out, stderr, err := e.run(codexHookPayload(t, e.home), "adoption-hook", "--phase", "post")
	took := time.Since(started)
	if err != nil || out != "" {
		t.Fatalf("hook must exit 0 with no stdout: err=%v stdout=%q stderr=%q", err, out, stderr)
	}
	if took > 400*time.Millisecond+hookProcessMargin {
		t.Fatalf("hook held the call for %v", took)
	}
	st := e.hookMisses()
	if st.HookMisses.Total != 1 || st.HookMisses.ByReason["timeout"] != 1 || st.HookMisses.BySource["codex"] != 1 {
		t.Fatalf("hook_misses = %+v", st.HookMisses)
	}
}

// The fast path still records normally and counts nothing.
func TestHookTimeLimitFastPathRecords(t *testing.T) {
	e := newEnv(t)
	out, stderr, err := e.run(claudeHookPayload(t), "ingest", "--source", "claude-code")
	if err != nil || out != "" {
		t.Fatalf("err=%v stdout=%q stderr=%q", err, out, stderr)
	}
	st := e.hookMisses()
	if st.TotalDesires != 1 || st.HookMisses.Total != 0 {
		t.Fatalf("stats = %+v", st)
	}
}
