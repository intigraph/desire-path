//go:build integration

package integration

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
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
	e.createStore()
	out, stderr, err := e.run(claudeHookPayload(t), "ingest", "--source", "claude-code")
	if err != nil || out != "" {
		t.Fatalf("err=%v stdout=%q stderr=%q", err, out, stderr)
	}
	st := e.hookMisses()
	if st.TotalDesires != 1 || st.HookMisses.Total != 0 {
		t.Fatalf("stats = %+v", st)
	}
}

// A payload fed by hand from a producer slower than the default limit, on a
// pipe and with no hook signal, is an ordinary command: it is recorded, not
// cut and counted as a miss.
func TestHookTimeLimitSlowManualPipeIsNotAHook(t *testing.T) {
	e := newEnv(t)
	cmd := exec.Command(dpBin, "ingest", "--source", "claude-code")
	cmd.Env = append(os.Environ(),
		"HOME="+e.home,
		"XDG_CONFIG_HOME="+filepath.Join(e.home, ".config"),
		"XDG_CACHE_HOME="+filepath.Join(e.home, ".cache"),
		"CLAUDE_PROJECT_DIR=",
		"CURSOR_PROJECT_DIR=",
	)
	pr, pw := io.Pipe()
	cmd.Stdin = pr
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pw.Write([]byte(`{"tool_name":"Read",`))
	time.Sleep(1500 * time.Millisecond)
	pw.Write([]byte(`"session_id":"m1","cwd":"/work","tool_input":{"path":"x"},"error":"no such file"}`))
	pw.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("manual ingest: %v\nstderr: %s", err, stderr.String())
	}
	if strings.Contains(stderr.String(), "time limit") {
		t.Fatalf("manual ingest was cut by the hook limit: %s", stderr.String())
	}
	st := e.hookMisses()
	if st.TotalDesires != 1 || st.HookMisses.Total != 0 {
		t.Fatalf("stats = %+v", st)
	}
}

// createStore is what a new install does before its first hook (dp init, dp
// migrate or any ordinary command): a hook never creates the store itself.
func (e *dpEnv) createStore() {
	e.t.Helper()
	e.mustRun(nil, "migrate")
}

// A new install whose first hooks come before any ordinary command: each hook
// exits 0 within its limit, counts store_migrating and creates nothing. One
// ordinary command creates the store, and every hook after it records.
func TestHookOnANewStoreCountsAMissAndCreatesNothing(t *testing.T) {
	e := newEnv(t)
	for range 3 {
		started := time.Now()
		out, stderr, err := e.run(claudeHookPayload(t), "ingest", "--source", "claude-code")
		if took := time.Since(started); took > time.Second+hookProcessMargin {
			t.Fatalf("hook held the call for %v", took)
		}
		if err != nil || out != "" {
			t.Fatalf("hook must exit 0 with no stdout: err=%v stdout=%q stderr=%q", err, out, stderr)
		}
		if !strings.Contains(stderr, "dp migrate") {
			t.Fatalf("the miss does not say how to create the store: %q", stderr)
		}
		if _, err := os.Stat(e.dbPath); !os.IsNotExist(err) {
			t.Fatalf("the hook created the store: %v", err)
		}
	}
	st := e.hookMisses() // dp stats: the ordinary command that creates it
	if st.TotalDesires != 0 || st.HookMisses.Total != 3 || st.HookMisses.ByReason["store_migrating"] != 3 {
		t.Fatalf("stats = %+v", st)
	}
	for range 2 {
		e.mustRun(claudeHookPayload(t), "ingest", "--source", "claude-code")
	}
	st = e.hookMisses()
	if st.TotalDesires != 2 || st.HookMisses.Total != 3 {
		t.Fatalf("after the store was created: %+v", st)
	}
}

// The upgrade path, end to end on the binary: after an upgrade that adds a
// migration every hook passes within its limit and records nothing, dp
// stats says the store needs a migration and how many calls were missed,
// and after dp migrate the hooks record again.
func TestUpgradeWithAMigrationIsVisibleAndFixedByDpMigrate(t *testing.T) {
	e := newEnv(t)
	e.createStore()
	db, err := sql.Open("sqlite", e.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE schema_version SET version = version - 1`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	before, _ := os.ReadFile(e.dbPath)

	paveCorrect := []byte(`{"session_id":"s1","hook_event_name":"PostToolUseFailure","tool_name":"Bash","tool_input":{"command":"false"},"error":"exit 1"}`)
	for _, call := range []struct {
		stdin []byte
		args  []string
	}{
		{claudeHookPayload(t), []string{"ingest", "--source", "claude-code"}},
		{claudeHookPayload(t), []string{"ingest", "--source", "claude-code"}},
		{paveCorrect, []string{"pave-correct"}},
		{paveCorrect, []string{"pave-check"}},
	} {
		started := time.Now()
		out, stderr, err := e.run(call.stdin, call.args...)
		if took := time.Since(started); took > time.Second+hookProcessMargin {
			t.Fatalf("%v held the call for %v", call.args, took)
		}
		if err != nil || out != "" {
			t.Fatalf("%v must exit 0 with no stdout: err=%v stdout=%q stderr=%q", call.args, err, out, stderr)
		}
	}
	if after, _ := os.ReadFile(e.dbPath); !bytes.Equal(before, after) {
		t.Fatal("a hook changed the store")
	}

	out, _ := e.mustRun(nil, "stats")
	for _, want := range []string{"Store needs migration", "2 calls missed as store_migrating", "Remedy: run dp migrate."} {
		if !strings.Contains(out, want) {
			t.Fatalf("dp stats does not say %q:\n%s", want, out)
		}
	}
	out, _ = e.mustRun(nil, "migrate")
	if !strings.Contains(out, "->") {
		t.Fatalf("dp migrate: %q", out)
	}
	if out, _ = e.mustRun(nil, "migrate"); !strings.Contains(out, "is current") {
		t.Fatalf("dp migrate again: %q", out)
	}
	e.mustRun(claudeHookPayload(t), "ingest", "--source", "claude-code")
	st := e.hookMisses()
	if st.HookMisses.Total != 2 {
		t.Fatalf("after dp migrate: %+v", st)
	}
	out, _ = e.mustRun(nil, "export", "--type", "invocations")
	if strings.Count(out, `"tool_name"`) != 1 {
		t.Fatalf("after dp migrate the hook did not record:\n%s", out)
	}
}
