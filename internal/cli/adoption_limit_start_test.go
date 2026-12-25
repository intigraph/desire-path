package cli

import (
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/store"
)

// The adoption hook arms its time limit once the payload shows a Codex call,
// as an unsignalled ingest hook does, not at process start: time spent before
// that (here a process that started long ago) does not count against it.
func TestAdoptionPostHookArmsItsLimitAfterThePayloadIsRead(t *testing.T) {
	payload := codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "1s")
	old := hookClockStart
	hookClockStart = func() time.Time { return time.Now().Add(-10 * time.Second) }
	t.Cleanup(func() { hookClockStart = old })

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
// however long before it the process started.
func TestAdoptionPostHookNeverTimesOutAClaudePayload(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("DP_HOOK_TIME_LIMIT", "1s")
	old := hookClockStart
	hookClockStart = func() time.Time { return time.Now().Add(-10 * time.Second) }
	t.Cleanup(func() { hookClockStart = old })

	claude := `{"session_id":"s","transcript_path":"/home/a/.claude/projects/p/0b1c.jsonl","hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{},"tool_response":{},"tool_use_id":"toolu_1"}`
	if _, err := runPostAdoptionHook(t, claude); err != nil {
		t.Fatal(err)
	}
	if st := hookMisses(t); st.Total != 0 {
		t.Fatalf("a Claude Code payload was counted: misses = %+v", st)
	}
}
