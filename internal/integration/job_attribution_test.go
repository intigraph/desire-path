//go:build integration

package integration

import (
	"os"
	"strings"
	"testing"
)

// TestHookProcessInheritsJobAttribution runs dp the way a hook does: as a
// child process of the agent, with the configured agent and task variables
// set in the parent's environment and nothing else passing them on.
func TestHookProcessInheritsJobAttribution(t *testing.T) {
	t.Setenv("JOB_AGENT", "job-0a1b2c")
	t.Setenv("JOB_TASK", "job-proj-x1.2")
	e := newEnv(t)
	cfg, err := os.ReadFile(e.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg = append(cfg, []byte(`
[entity_use]
agent_env = "JOB_AGENT"
task_env = "JOB_TASK"
read_tools = ["mcp__*quipu*"]
write_tools = ["*import*"]
`)...)
	if err := os.WriteFile(e.cfgPath, cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	read := []byte(`{"tool_name":"mcp__quipu__quipu_search","session_id":"job-session","hook_event_name":"PostToolUse","tool_use_id":"t1","tool_input":{"query":"desire path"},"tool_response":[{"type":"text","text":"ok"}]}`)
	write := []byte(`{"tool_name":"mcp__quipu__quipu_import","session_id":"job-session","hook_event_name":"PostToolUse","tool_use_id":"t2","tool_input":{"turtle":"synthetic-write-body"},"tool_response":"ok"}`)
	e.createStore()
	e.mustRun(read, "ingest", "--source", "claude-code")
	e.mustRun(write, "ingest", "--source", "claude-code")
	out, _ := e.mustRun(nil, "export", "--type", "invocations")
	out = strings.ReplaceAll(out, `\"`, `"`)
	for _, want := range []string{`"job_agent":"job-0a1b2c"`, `"job_task":"job-proj-x1.2"`, `"tool_input":{"query":"desire path"}`} {
		if !strings.Contains(out, want) {
			t.Errorf("exported row lacks %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, "synthetic-write-body") {
		t.Errorf("a write tool's input was kept:\n%s", out)
	}
}
