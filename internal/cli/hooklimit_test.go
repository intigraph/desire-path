package cli

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/ingest"
	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
)

// hookTestMargin is the slack a hook may take past its limit in a test: the
// miss count's own cap plus scheduling noise on a loaded machine.
const hookTestMargin = 250 * time.Millisecond

// Tests run many hooks in one long-lived process, so each hook's clock starts
// when the hook does, not when the test binary did.
func init() { hookClockStart = time.Now }

const claudeHookPayload = `{"session_id":"c1","transcript_path":"/tmp/c1.jsonl","cwd":"/work","hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"/x"},"tool_response":{}}`

func runIngestHook(t *testing.T, src, stdin string) (stdout string, err error) {
	t.Helper()
	pipeStdin(t, stdin)
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	var stderr bytes.Buffer
	rootCmd.SetErr(&stderr)
	rootCmd.SetArgs([]string{"ingest", "--source", src, "--db", dbPath})
	err = rootCmd.Execute()
	w.Close()
	os.Stdout = oldStdout
	rootCmd.SetErr(nil)
	var buf bytes.Buffer
	buf.ReadFrom(r)
	return buf.String(), err
}

func withRemoteStore(t *testing.T, url string) {
	t.Helper()
	oldMode, oldURL := storeMode, remoteURL
	storeMode, remoteURL = "remote", url
	t.Cleanup(func() { storeMode, remoteURL = oldMode, oldURL })
}

func hookMisses(t *testing.T) HookMissStats {
	t.Helper()
	st, err := readHookMisses(hookMissPath(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestHookTimeLimitDefaultsToOneSecond(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "")
	t.Setenv("DP_CODEX_HOOK_BUDGET", "")
	if got := hookTimeLimit(); got != time.Second {
		t.Fatalf("default limit = %v", got)
	}
}

func TestHookTimeLimitIsConfigurable(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "")
	t.Setenv("DP_CODEX_HOOK_BUDGET", "")
	if err := os.WriteFile(configPath, []byte("hook_time_limit = \"2500ms\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := hookTimeLimit(); got != 2500*time.Millisecond {
		t.Fatalf("config limit = %v", got)
	}
	t.Setenv("DP_HOOK_TIME_LIMIT", "400ms")
	if got := hookTimeLimit(); got != 400*time.Millisecond {
		t.Fatalf("env limit = %v", got)
	}
	t.Setenv("DP_HOOK_TIME_LIMIT", "nonsense")
	if got := hookTimeLimit(); got != 2500*time.Millisecond {
		t.Fatalf("an unreadable env value must fall back to config, got %v", got)
	}
}

// The older per-call Codex budget can lower the total but never raise it.
func TestCodexBudgetCannotExceedTheTotal(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "")
	t.Setenv("DP_CODEX_HOOK_BUDGET", "3s")
	if got := hookTimeLimit(); got != time.Second {
		t.Fatalf("a 3s per-call budget raised the total to %v", got)
	}
	t.Setenv("DP_CODEX_HOOK_BUDGET", "200ms")
	if got := hookTimeLimit(); got != 200*time.Millisecond {
		t.Fatalf("limit = %v", got)
	}
}

// A slow remote store: the Claude Code hook returns within its limit, exits
// 0 with nothing on stdout, and the miss is counted as a timeout. The run
// has no hook signal, so its limit starts once the hook payload is read.
func TestClaudeHookPassesWithinTheLimitOnASlowRemote(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "300ms")
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	defer close(release)
	withRemoteStore(t, srv.URL)

	started := time.Now()
	out, err := runIngestHook(t, "claude-code", claudeHookPayload)
	took := time.Since(started)
	if err != nil || out != "" {
		t.Fatalf("hook must exit 0 with no stdout: err=%v stdout=%q", err, out)
	}
	if took > 300*time.Millisecond+hookTestMargin {
		t.Fatalf("hook held the call for %v", took)
	}
	st := hookMisses(t)
	if st.Total != 1 || st.ByReason[missTimeout] != 1 || st.BySource["claude-code"] != 1 {
		t.Fatalf("misses = %+v", st)
	}
}

// An unreachable remote fails fast: the call passes and the reason is named.
func TestClaudeHookCountsAnUnreachableRemote(t *testing.T) {
	codexHookEnv(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	withRemoteStore(t, url)

	out, err := runIngestHook(t, "claude-code", claudeHookPayload)
	if err != nil || out != "" {
		t.Fatalf("err=%v stdout=%q", err, out)
	}
	if st := hookMisses(t); st.Total != 1 || st.ByReason[missRemoteUnreachable] != 1 {
		t.Fatalf("misses = %+v", st)
	}
}

// The fast path still records, and counts nothing.
func TestClaudeHookFastPathRecords(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "")
	out, err := runIngestHook(t, "claude-code", claudeHookPayload)
	if err != nil || out != "" {
		t.Fatalf("err=%v stdout=%q", err, out)
	}
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
	if err != nil || len(rows) != 1 || rows[0].ToolName != "Read" {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	if st := hookMisses(t); st.Total != 0 {
		t.Fatalf("a recorded call was counted as missed: %+v", st)
	}
}

// A payload piped in by hand is not a hook: its errors are still errors.
func TestManualIngestKeepsItsErrors(t *testing.T) {
	codexHookEnv(t)
	if _, err := runIngestHook(t, "claude-code", "{not json"); err == nil {
		t.Fatal("malformed manual input must still fail")
	}
	if st := hookMisses(t); st.Total != 0 {
		t.Fatalf("a manual ingest was counted as a missed hook record: %+v", st)
	}
}

// A stalled stdin is inside the limit too: the harness never closing the
// pipe must not hold the call. Claude Code's hook signal says it is a hook
// before anything is read.
func TestHookLimitCoversReadingStdin(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/work")
	t.Setenv("DP_HOOK_TIME_LIMIT", "200ms")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	oldStdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = oldStdin }()
	w.WriteString(`{"hook_event_name":"PostToolUse"`)
	rootCmd.SetArgs([]string{"ingest", "--source", "claude-code", "--db", dbPath})
	started := time.Now()
	if err := rootCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 200*time.Millisecond+hookTestMargin {
		t.Fatalf("hook held the call for %v", took)
	}
	if st := hookMisses(t); st.ByReason[missTimeout] != 1 {
		t.Fatalf("misses = %+v", st)
	}
}

// A payload fed by hand from a slow producer that is not a terminal and not
// a hook is never cut by the hook limit: the run has no hook signal, so the
// limit has not started while the input is still arriving.
func TestSlowManualIngestIsNotCutByTheHookLimit(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "200ms")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = oldStdin }()
	go func() {
		w.WriteString(`{"tool_name":"Read",`)
		time.Sleep(1200 * time.Millisecond)
		w.WriteString(`"session_id":"m1","cwd":"/work","tool_input":{"file_path":"/x"}}`)
		w.Close()
	}()
	var stderr bytes.Buffer
	rootCmd.SetErr(&stderr)
	defer rootCmd.SetErr(nil)
	rootCmd.SetArgs([]string{"ingest", "--source", "claude-code", "--db", dbPath})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("manual ingest: %v (stderr %s)", err, stderr.String())
	}
	if strings.Contains(stderr.String(), "time limit") {
		t.Fatalf("manual ingest was cut by the hook limit: %s", stderr.String())
	}
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
	if err != nil || len(rows) != 1 || rows[0].ToolName != "Read" {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	if st := hookMisses(t); st.Total != 0 {
		t.Fatalf("a manual ingest was counted as a missed hook record: %+v", st)
	}
}

// Counting never blocks: an unwritable counter is reported and dropped.
func TestCountHookMissNeverFailsTheHook(t *testing.T) {
	codexHookEnv(t)
	dbPath = filepath.Join(t.TempDir(), "no-such-dir", "dp.db")
	var stderr bytes.Buffer
	if err := runHook(&stderr, "codex", time.Second, true, func(*hookRun) error { return errors.New("x") }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "not counted") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func TestClassifyHookErr(t *testing.T) {
	cases := map[string]error{
		missStoreBusy:      errors.New("record invocation: database is locked (5) (SQLITE_BUSY)"),
		missPayloadInvalid: missed(missPayloadInvalid, errors.New("extracting fields")),
		missOther:          errors.New("something else"),
		missTimeout:        context.DeadlineExceeded,
		// A remote store that cannot be reached while it is opened is
		// remote_unreachable, not store_unavailable.
		missRemoteUnreachable: missed(missStoreUnavailable, fmt.Errorf("open store: %w",
			&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")})),
		missStoreUnavailable: missed(missStoreUnavailable, errors.New("open store: permission denied")),
	}
	for want, err := range cases {
		if got := classifyHookErr(err); got != want {
			t.Errorf("classify(%v) = %q, want %q", err, got, want)
		}
	}
}

func TestReadHookMissesBoundsReasons(t *testing.T) {
	path := filepath.Join(t.TempDir(), hookMissFile)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	lines := "2026-12-25T11:00:00Z timeout codex\n" +
		"2026-12-20T11:00:00Z store_busy claude-code\n" +
		"2026-12-25T11:30:00Z made_up_reason codex\n" +
		"garbage line\n"
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := readHookMisses(path, now)
	if err != nil {
		t.Fatal(err)
	}
	if st.Total != 3 || st.Last24h != 2 || st.ByReason[missOther] != 1 || st.ByReason["made_up_reason"] != 0 {
		t.Fatalf("stats = %+v", st)
	}
}

// slowDesireStore writes invocations at once but holds every desire insert,
// as a store does when the limit runs out between the two writes.
type slowDesireStore struct {
	store.Store
	release chan struct{}
}

func (s slowDesireStore) RecordDesire(ctx context.Context, d model.Desire) error {
	<-s.release
	return s.Store.RecordDesire(ctx, d)
}

// A failed call whose invocation row is written but whose desire is not when
// the limit runs out is counted as partial, not as a timeout.
func TestHookCountsAPartlyWrittenRecordAsPartial(t *testing.T) {
	codexHookEnv(t)
	base, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	slow := slowDesireStore{Store: base, release: make(chan struct{})}
	defer close(slow.release)
	fields := &source.Fields{ToolName: "Bash", InstanceID: "s1", Error: "exit 1"}

	var stderr bytes.Buffer
	err = runHook(&stderr, "codex", 200*time.Millisecond, true, func(h *hookRun) error {
		_, err := ingest.IngestFields(context.Background(), invocationWatch{Store: slow, h: h}, fields, "codex")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	st := hookMisses(t)
	if st.Total != 1 || st.ByReason[missPartial] != 1 {
		t.Fatalf("misses = %+v, stderr %s", st, stderr.String())
	}
	if !strings.Contains(stderr.String(), "partly recorded") {
		t.Errorf("stderr = %s", stderr.String())
	}
}

// When the limit runs out after the call is recorded but while the adoption
// collector is still observing it, the lost observation is counted.
func TestHookCountsAnAbandonedAdoptionObservation(t *testing.T) {
	codexHookEnv(t)
	release := make(chan struct{})
	defer close(release)
	var stderr bytes.Buffer
	err := runHook(&stderr, "codex", 100*time.Millisecond, true, func(h *hookRun) error {
		h.markRecorded()
		h.markAdopting()
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	st := hookMisses(t)
	if st.Total != 1 || st.ByReason[missAdoptionAbandoned] != 1 {
		t.Fatalf("misses = %+v, stderr %s", st, stderr.String())
	}
	// A recorded call with no collector running is still not a miss.
	err = runHook(&stderr, "codex", 50*time.Millisecond, true, func(h *hookRun) error {
		h.markRecorded()
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if st := hookMisses(t); st.Total != 1 {
		t.Fatalf("a late finish after the record was counted: %+v", st)
	}
}

// Credential redaction runs inside the hook, so a slow redaction pass counts
// against the one total limit: the call passes within the limit, nothing is
// written to stdout, no row is stored, and the miss is counted as a timeout.
func TestHookLimitCoversASlowRedaction(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/work")
	t.Setenv("DP_HOOK_TIME_LIMIT", "200ms")
	// The stalled pass never returns, as in a hook process that exits at its
	// limit: the abandoned run must not write into the test's directory
	// while it is being removed.
	entered := make(chan struct{}, 1)
	restore := ingest.SetRedactionStall(func() {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {}
	})
	defer restore()

	started := time.Now()
	out, err := runIngestHook(t, "claude-code", claudeHookPayload)
	took := time.Since(started)
	if err != nil || out != "" {
		t.Fatalf("hook must exit 0 with no stdout: err=%v stdout=%q", err, out)
	}
	select {
	case <-entered:
	default:
		t.Fatal("the hook never reached the redaction pass")
	}
	if took > 200*time.Millisecond+hookTestMargin {
		t.Fatalf("a slow redaction held the call for %v", took)
	}
	st := hookMisses(t)
	if st.Total != 1 || st.ByReason[missTimeout] != 1 || st.BySource["claude-code"] != 1 {
		t.Fatalf("misses = %+v", st)
	}
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
	if err != nil || len(rows) != 0 {
		t.Fatalf("a call cut off before redaction finished was stored: rows=%+v err=%v", rows, err)
	}
}

// A hook on a store that does not exist yet, or needs a migration, returns
// within its limit, counts store_migrating, stores nothing and leaves the
// store as it was. The next ordinary command creates or migrates it, and the
// next hook records.
func TestHookNeverCreatesOrMigratesTheStore(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T)
	}{
		{"missing", func(t *testing.T) {
			if err := os.Remove(dbPath); err != nil {
				t.Fatal(err)
			}
		}},
		{"older schema", func(t *testing.T) {
			db, err := sql.Open("sqlite", dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`UPDATE schema_version SET version = version - 1`); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			codexHookEnv(t)
			t.Setenv("CLAUDE_PROJECT_DIR", "/work")
			t.Setenv("DP_HOOK_TIME_LIMIT", "300ms")
			tc.setup(t)
			before, _ := os.ReadFile(dbPath)

			started := time.Now()
			out, err := runIngestHook(t, "claude-code", claudeHookPayload)
			if took := time.Since(started); took > 300*time.Millisecond+hookTestMargin {
				t.Fatalf("hook held the call for %v", took)
			}
			if err != nil || out != "" {
				t.Fatalf("hook must exit 0 with no stdout: err=%v stdout=%q", err, out)
			}
			if st := hookMisses(t); st.Total != 1 || st.ByReason[missStoreMigrating] != 1 {
				t.Fatalf("misses = %+v", st)
			}
			if _, err := os.Stat(dbPath); tc.name == "missing" && err == nil {
				t.Fatal("the hook created the store")
			}
			after, _ := os.ReadFile(dbPath)
			if !bytes.Equal(before, after) {
				t.Fatal("the hook changed the store")
			}

			// The next ordinary command creates or migrates the store.
			s, err := store.New(dbPath)
			if err != nil {
				t.Fatalf("store not openable after the hook: %v", err)
			}
			rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
			s.Close()
			if err != nil || len(rows) != 0 {
				t.Fatalf("the missed hook stored %d rows, %v", len(rows), err)
			}
			if _, err := runIngestHook(t, "claude-code", claudeHookPayload); err != nil {
				t.Fatal(err)
			}
			s, err = store.New(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{}); err != nil || len(rows) != 1 {
				t.Fatalf("next hook after the migration: %d rows, %v", len(rows), err)
			}
			if st := hookMisses(t); st.Total != 1 {
				t.Fatalf("misses after the migration = %+v", st)
			}
		})
	}
}
