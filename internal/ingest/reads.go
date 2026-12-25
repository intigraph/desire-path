package ingest

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/scbrown/desire-path/internal/source"
)

// readPrograms are the Bash programs whose input names what a Quipu read
// targeted: the item shown, the query asked, the URL fetched.
var readPrograms = map[string]bool{"sd": true, "st-context": true, "cy": true, "curl": true}

// maxReadInputBytes bounds a kept input. Read inputs are small (a query or a
// command line); anything larger is recorded as omitted rather than stored.
const maxReadInputBytes = 64 << 10

// IsQuipuTool reports whether a tool name is a Quipu MCP tool, whichever
// server exposes it (mcp__quipu__*, mcp__<server>__quipu_*).
func IsQuipuTool(name string) bool {
	return strings.HasPrefix(name, "mcp__") && strings.Contains(strings.ToLower(name), "quipu")
}

// IsReadCall reports whether a call is a Quipu read whose input dp keeps: a
// Quipu MCP tool, or a shell command whose parsed programs include sd,
// st-context, cy or curl. argv0 is the command_argv0 bashEvidence recorded.
func IsReadCall(toolName string, argv0 []string) bool {
	if IsQuipuTool(toolName) {
		return true
	}
	for _, name := range argv0 {
		if readPrograms[name] {
			return true
		}
	}
	return false
}

// readEvidence copies fields and adds, in metadata only:
//
//   - shanty_agent and shanty_task, from the hook process environment, so a
//     row names the job and task it came from without a join;
//   - tool_input, for Quipu reads only (IsReadCall), so the read's target is
//     not lost. It is kept exactly like tool_response: in the local store,
//     never sent anywhere by ingest.
//
// Every other call's input is still dropped.
func readEvidence(fields *source.Fields) *source.Fields {
	agent := boundedEnv("SHANTY_AGENT")
	task := boundedEnv("SHANTY_TASK")
	var argv0 []string
	if raw, ok := fields.Extra["command_argv0"]; ok {
		_ = json.Unmarshal(raw, &argv0)
	}
	keep := len(fields.ToolInput) > 0 && string(fields.ToolInput) != "null" && IsReadCall(fields.ToolName, argv0)
	// An input that is not JSON would make the whole row unstorable.
	keep = keep && json.Valid(fields.ToolInput)
	if agent == "" && task == "" && !keep {
		return fields
	}
	f := *fields
	f.Extra = make(map[string]json.RawMessage, len(fields.Extra)+3)
	for key, value := range fields.Extra {
		f.Extra[key] = value
	}
	if agent != "" {
		f.Extra["shanty_agent"], _ = json.Marshal(agent)
	}
	if task != "" {
		f.Extra["shanty_task"], _ = json.Marshal(task)
	}
	if keep {
		if len(fields.ToolInput) > maxReadInputBytes {
			f.Extra["tool_input_omitted"], _ = json.Marshal("oversize")
		} else {
			f.Extra["tool_input"] = fields.ToolInput
		}
	}
	return &f
}

// boundedEnv reads an attribution variable. These are declared labels, not
// authentication; an implausibly long value is dropped rather than stored.
func boundedEnv(key string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if len(v) > 200 {
		return ""
	}
	return v
}
