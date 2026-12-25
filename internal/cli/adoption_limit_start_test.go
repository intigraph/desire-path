package cli

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

// startPostAdoptionHook runs the post adoption hook on a stdin that the test
// writes later (or never), and returns the write end and the hook's result.
func startPostAdoptionHook(t *testing.T) (stdin *os.File, result <-chan error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); r.Close() })
	os.Stdin = r
	adoptionPhase = "post"
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	done := make(chan error, 1)
	go func() { done <- runAdoptionHook(cmd, nil) }()
	return w, done
}

// clockStartedLongAgo makes the process start well before the hook runs.
func clockStartedLongAgo(t *testing.T) {
	t.Helper()
	old := hookClockStart
	hookClockStart = func() time.Time { return time.Now().Add(-10 * time.Second) }
	t.Cleanup(func() { hookClockStart = old })
}

// Under Codex, which sets no hook signal of its own, the limit counts from
// the start of the process: a stdin that never arrives is cut by it.
func TestAdoptionPostHookUnderCodexLimitsReadingStdin(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "50ms")

	_, result := startPostAdoptionHook(t) // stdin is never written
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("hook must exit 0: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("reading stdin under Codex has no time limit")
	}
	if st := hookMisses(t); st.ByReason[missTimeout] != 1 || st.BySource["codex"] != 1 {
		t.Fatalf("misses = %+v, want one Codex timeout", st)
	}
}

// Under Claude Code (CLAUDE_PROJECT_DIR set) the same line arms its limit
// only once the payload shows a Codex call: time spent before that (here a
// process that started long ago) does not count against it.
func TestAdoptionPostHookUnderClaudeArmsItsLimitAfterThePayloadIsRead(t *testing.T) {
	payload := codexHookEnv(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/work")
	t.Setenv("DP_HOOK_TIME_LIMIT", "1s")
	clockStartedLongAgo(t)

	if out, err := runPostAdoptionHook(t, payload); err != nil || out != "" {
		t.Fatalf("hook must exit 0 with no stdout: err=%v stdout=%q", err, out)
	}
	if st := hookMisses(t); st.Total != 0 {
		t.Fatalf("the limit counted time before the payload was read: misses = %+v", st)
	}
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.ListInvocations(t.Context(), store.InvocationOpts{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("invocations = %d (err %v), want the Codex call recorded", len(rows), err)
	}
}

// A Claude Code payload on the same line is never counted as a Codex miss,
// however slowly it arrives. The payload is written only after a limit
// counted from process start would long have run out, so a limit that
// counted the read always fires first.
func TestAdoptionPostHookNeverTimesOutAClaudePayload(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/work")
	t.Setenv("DP_HOOK_TIME_LIMIT", "1ms")
	clockStartedLongAgo(t)

	stdin, result := startPostAdoptionHook(t)
	time.Sleep(200 * time.Millisecond)
	select {
	case err := <-result:
		t.Fatalf("the hook ended before its payload arrived (err %v): reading stdin was timed", err)
	default:
	}
	claude := `{"session_id":"s","transcript_path":"/home/a/.claude/projects/p/0b1c.jsonl","hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{},"tool_response":{},"tool_use_id":"toolu_1"}`
	if _, err := stdin.WriteString(claude); err != nil {
		t.Fatal(err)
	}
	stdin.Close()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if st := hookMisses(t); st.Total != 0 {
		t.Fatalf("a Claude Code payload was counted: misses = %+v", st)
	}
}
