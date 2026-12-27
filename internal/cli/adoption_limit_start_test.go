package cli

import (
	"context"
	"os"
	"strings"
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

// The limit does not depend on the environment: with Claude Code's hook
// signal set (as a Codex process started from a Claude Code session would
// inherit it) a stdin that never arrives is still cut and counted.
func TestAdoptionPostHookLimitsReadingStdinWithClaudeSignalSet(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/work")
	t.Setenv("DP_HOOK_TIME_LIMIT", "50ms")

	_, result := startPostAdoptionHook(t) // stdin is never written
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("hook must exit 0: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("reading stdin is untimed when CLAUDE_PROJECT_DIR is set")
	}
	if st := hookMisses(t); st.ByReason[missTimeout] != 1 || st.BySource["codex"] != 1 {
		t.Fatalf("misses = %+v, want one Codex timeout", st)
	}
}

// A Codex payload that has started to arrive, rollout and all, and then
// stalls is cut and counted, with or without Claude Code's hook signal.
func TestAdoptionPostHookCountsAStalledCodexPayload(t *testing.T) {
	for _, claudeDir := range []string{"", "/work"} {
		t.Run("CLAUDE_PROJECT_DIR="+claudeDir, func(t *testing.T) {
			payload := codexHookEnv(t)
			t.Setenv("CLAUDE_PROJECT_DIR", claudeDir)
			t.Setenv("DP_HOOK_TIME_LIMIT", "50ms")

			stdin, result := startPostAdoptionHook(t)
			cut := strings.Index(payload, `"tool_name"`)
			if _, err := stdin.WriteString(payload[:cut]); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-result:
				if err != nil {
					t.Fatalf("hook must exit 0: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("a stalled Codex payload has no time limit")
			}
			if st := hookMisses(t); st.ByReason[missTimeout] != 1 || st.BySource["codex"] != 1 {
				t.Fatalf("misses = %+v, want one Codex timeout", st)
			}
		})
	}
}

// With Claude Code's hook signal set, a Codex call is still recorded as usual.
func TestAdoptionPostHookRecordsCodexCallWithClaudeSignalSet(t *testing.T) {
	payload := codexHookEnv(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/work")

	if out, err := runPostAdoptionHook(t, payload); err != nil || out != "" {
		t.Fatalf("hook must exit 0 with no stdout: err=%v stdout=%q", err, out)
	}
	if st := hookMisses(t); st.Total != 0 {
		t.Fatalf("misses = %+v, want none", st)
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

// The same line runs under Claude Code. A Claude Code payload is told apart
// by its own content: once its transcript (not a Codex rollout) has arrived,
// a limit that runs out ends the run without counting a Codex miss. The
// payload stalls until long after the limit, so a run that counted it would
// have done so.
func TestAdoptionPostHookNeverCountsAClaudePayload(t *testing.T) {
	for _, claudeDir := range []string{"", "/work"} {
		t.Run("CLAUDE_PROJECT_DIR="+claudeDir, func(t *testing.T) {
			codexHookEnv(t)
			t.Setenv("CLAUDE_PROJECT_DIR", claudeDir)
			t.Setenv("DP_HOOK_TIME_LIMIT", "50ms")

			stdin, result := startPostAdoptionHook(t)
			head := `{"session_id":"s","transcript_path":"/home/a/.claude/projects/p/0b1c.jsonl","hook_event_name":"PostToolUse",`
			if _, err := stdin.WriteString(head); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-result:
				if err != nil {
					t.Fatalf("hook must exit 0: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("a stalled payload has no time limit")
			}
			if st := hookMisses(t); st.Total != 0 {
				t.Fatalf("a Claude Code payload was counted: misses = %+v", st)
			}
		})
	}
}

// A complete Claude Code payload is the collector's alone and is never
// counted as a Codex call.
func TestAdoptionPostHookNeverCountsACompleteClaudePayload(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/work")
	t.Setenv("DP_HOOK_TIME_LIMIT", "1s")

	claude := `{"session_id":"s","transcript_path":"/home/a/.claude/projects/p/0b1c.jsonl","hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{},"tool_response":{},"tool_use_id":"toolu_1"}`
	if _, err := runPostAdoptionHook(t, claude); err != nil {
		t.Fatal(err)
	}
	if st := hookMisses(t); st.Total != 0 {
		t.Fatalf("a Claude Code payload was counted: misses = %+v", st)
	}
}
