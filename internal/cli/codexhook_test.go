package cli

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

// codexHookEnv points dp at a scratch store and a rollout holding one failed
// shell call, and returns that call's PostToolUse payload.
func codexHookEnv(t *testing.T) (payload string) {
	t.Helper()
	resetFlags(t)
	dir := t.TempDir()
	t.Setenv("DESIRE_PATH_METRICS_PUSHGATEWAY", "")
	t.Setenv("DP_SIGNPOST_ADOPTION_DIR", "")
	for _, k := range hookSignalEnv {
		t.Setenv(k, "")
	}
	oldCfg, oldDB, oldStdin, oldPhase, oldWait := configPath, dbPath, os.Stdin, adoptionPhase, source.CodexRolloutWait
	configPath, dbPath = filepath.Join(dir, "config.toml"), filepath.Join(dir, "dp.db")
	t.Cleanup(func() {
		configPath, dbPath, os.Stdin, adoptionPhase, source.CodexRolloutWait = oldCfg, oldDB, oldStdin, oldPhase, oldWait
	})
	// As dp init does before it installs the hooks: a hook never creates
	// the store itself.
	if err := prepareStore(); err != nil {
		t.Fatal(err)
	}
	rollout := filepath.Join(dir, "rollout-2026-12-24T19-54-36-s1.jsonl")
	item := `{"type":"event_msg","payload":{"type":"item_completed","turn_id":"t1","item":{"type":"CommandExecution","id":"exec-fail-1","status":"failed","exit_code":1}}}` + "\n"
	if err := os.WriteFile(rollout, []byte(item), 0o600); err != nil {
		t.Fatal(err)
	}
	return `{"session_id":"s1","turn_id":"t1","transcript_path":"` + rollout + `","cwd":"/work","hook_event_name":"PostToolUse",` +
		`"model":"m","permission_mode":"default","tool_name":"Bash","tool_input":{"command":"false"},"tool_response":"","tool_use_id":"exec-fail-1"}`
}

func runPostAdoptionHook(t *testing.T, stdin string) (stdout string, err error) {
	t.Helper()
	pipeStdin(t, stdin)
	adoptionPhase = "post"
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err = runAdoptionHook(cmd, nil)
	w.Close()
	os.Stdout = oldStdout
	var buf bytes.Buffer
	buf.ReadFrom(r)
	return buf.String(), err
}

// The hook line Codex already runs on every PostToolUse records the call.
func TestAdoptionPostHookRecordsCodexCallAndDesire(t *testing.T) {
	payload := codexHookEnv(t)
	out, err := runPostAdoptionHook(t, payload)
	if err != nil || out != "" {
		t.Fatalf("hook must exit 0 with no stdout: err=%v stdout=%q", err, out)
	}
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("invocations=%d err=%v", len(rows), err)
	}
	inv := rows[0]
	if inv.Source != "codex" || inv.ToolName != "Bash" || inv.InstanceID != "s1" || !inv.IsError || inv.Error != "exit code 1" || inv.TurnID != "s1:t1" {
		t.Fatalf("invocation = %+v", inv)
	}
	desires, err := s.ListDesires(context.Background(), store.ListOpts{})
	if err != nil || len(desires) != 1 || desires[0].ToolName != "Bash" {
		t.Fatalf("desires=%+v err=%v", desires, err)
	}
}

// Claude Code calls are recorded by their own ingest hook, never here too.
func TestAdoptionPostHookDoesNotRecordClaudeCalls(t *testing.T) {
	codexHookEnv(t)
	claude := `{"session_id":"c1","transcript_path":"/home/a/.claude/projects/p/c1.jsonl","hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{},"tool_response":{},"tool_use_id":"toolu_1"}`
	if _, err := runPostAdoptionHook(t, claude); err != nil {
		t.Fatal(err)
	}
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{}); err != nil || len(rows) != 0 {
		t.Fatalf("a Claude Code call was recorded from the adoption hook: %d rows, %v", len(rows), err)
	}
}

// A dp failure never stops a Codex turn: a store that cannot be opened.
func TestCodexHookFailsOpenWhenTheStoreIsUnavailable(t *testing.T) {
	payload := codexHookEnv(t)
	dbPath = filepath.Join(t.TempDir(), "missing-dir", "sub", "dp.db")
	os.WriteFile(filepath.Dir(filepath.Dir(dbPath)), []byte("a file, not a directory"), 0o600)
	out, err := runPostAdoptionHook(t, payload)
	if err != nil || out != "" {
		t.Fatalf("err=%v stdout=%q", err, out)
	}
}

// A store locked by another writer would otherwise wait out its busy timeout
// on every statement. dp's own time limit ends the hook first.
func TestCodexHookFailsOpenWithinItsTimeLimitOnALockedStore(t *testing.T) {
	payload := codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "300ms")
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")

	started := time.Now()
	out, err := runPostAdoptionHook(t, payload)
	if err != nil || out != "" {
		t.Fatalf("err=%v stdout=%q", err, out)
	}
	if took := time.Since(started); took > 300*time.Millisecond+hookTestMargin {
		t.Fatalf("hook held the turn for %v on a locked store", took)
	}
	// countHookMiss can stop waiting before its writer finishes. Allow
	// the append to land only after checking the hook's elapsed time.
	deadline := time.Now().Add(time.Second)
	st := hookMisses(t)
	for st.Total == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		st = hookMisses(t)
	}
	if st.Total != 1 || st.ByReason[missTimeout]+st.ByReason[missStoreBusy] != 1 {
		t.Fatalf("misses = %+v", st)
	}
}

func TestIngestCodexFailsOpenOnMalformedInput(t *testing.T) {
	codexHookEnv(t)
	pipeStdin(t, "{not json")
	rootCmd.SetArgs([]string{"ingest", "--source", "codex"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("dp ingest --source codex must exit 0: %v", err)
	}
}

func TestRunHookRecoversPanicsAndErrors(t *testing.T) {
	codexHookEnv(t)
	var stderr bytes.Buffer
	if err := runHook(&stderr, "codex", time.Second, true, func(*hookRun) error { panic("boom") }); err != nil {
		t.Fatal(err)
	}
	if err := runHook(&stderr, "codex", time.Second, true, func(*hookRun) error { return errors.New("store refused") }); err != nil {
		t.Fatal(err)
	}
	if err := runHook(&stderr, "codex", 20*time.Millisecond, true, func(*hookRun) error { time.Sleep(time.Second); return nil }); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"boom", "store refused", "time limit"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr lacks %q: %s", want, stderr.String())
		}
	}
	st, err := readHookMisses(hookMissPath(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if st.Total != 3 || st.ByReason[missPanic] != 1 || st.ByReason[missOther] != 1 || st.ByReason[missTimeout] != 1 {
		t.Fatalf("misses = %+v", st)
	}
}

func TestCodexInitInstallsTheBundlesPostToolUseLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	codex := source.Get("codex").(source.Installer)
	if err := codex.Install(source.InstallOpts{SettingsPath: path}); err != nil {
		t.Fatal(err)
	}
	cfg, err := readHooksConfig(path, "codex")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, raw := range groupsFor(cfg, "PostToolUse") {
		g, _ := raw.(map[string]any)
		if g["matcher"] == ".*" && groupHasCommand(g, "dp adoption-hook --phase post") {
			found = true
		}
	}
	if !found {
		t.Fatal("dp init --source codex does not install the bundle's PostToolUse line")
	}
	for _, h := range bundleHooksFor(HookBundle(), "codex") {
		if h.event == "PostToolUse" && h.matcher == ".*" && h.command == "dp adoption-hook --phase post" {
			return
		}
	}
	t.Fatal("the bundle no longer carries the line Codex records through")
}

// A shell call whose rollout record never appears is still written, with an
// unknown outcome, inside the total limit: the rollout wait leaves room.
func TestCodexHookWritesTheRowWhenTheRolloutRecordIsLate(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "")
	t.Setenv("DP_CODEX_HOOK_BUDGET", "")
	dir := filepath.Dir(dbPath)
	rollout := filepath.Join(dir, "rollout-2026-12-24T19-54-36-s2.jsonl")
	if err := os.WriteFile(rollout, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	source.CodexRolloutWait = 5 * time.Second
	payload := `{"session_id":"s2","turn_id":"t1","transcript_path":"` + rollout + `","cwd":"/work","hook_event_name":"PostToolUse",` +
		`"tool_name":"Bash","tool_input":{"command":"true"},"tool_response":"","tool_use_id":"exec-late-1"}`
	started := time.Now()
	if _, err := runPostAdoptionHook(t, payload); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > time.Second+hookTestMargin {
		t.Fatalf("hook held the call for %v", took)
	}
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%d err=%v misses=%+v", len(rows), err, hookMisses(t))
	}
}
