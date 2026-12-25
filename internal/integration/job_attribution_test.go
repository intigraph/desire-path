//go:build integration

package integration

import (
	"strings"
	"testing"
)

// TestHookProcessInheritsJobAttribution runs dp the way a hook does: as a
// child process of the agent, with SHANTY_AGENT and SHANTY_TASK set in the
// parent's environment and nothing else passing them on.
func TestHookProcessInheritsJobAttribution(t *testing.T) {
	t.Setenv("SHANTY_AGENT", "eph-task-0a1b2c")
	t.Setenv("SHANTY_TASK", "eph-task-aegis-x1.2")
	e := newEnv(t)
	payload := []byte(`{"tool_name":"mcp__quipu__quipu_search","session_id":"job-session","hook_event_name":"PostToolUse","tool_use_id":"t1","tool_input":{"query":"desire path"},"tool_response":[{"type":"text","text":"ok"}]}`)
	e.mustRun(payload, "ingest", "--source", "claude-code")
	out, _ := e.mustRun(nil, "export", "--type", "invocations")
	for _, want := range []string{`"shanty_agent":"eph-task-0a1b2c"`, `"shanty_task":"eph-task-aegis-x1.2"`, `"tool_input":{"query":"desire path"}`} {
		if !strings.Contains(strings.ReplaceAll(out, `\"`, `"`), want) {
			t.Errorf("exported row lacks %s:\n%s", want, out)
		}
	}
}
