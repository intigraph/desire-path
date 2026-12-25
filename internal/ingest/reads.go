package ingest

import (
	"encoding/json"
	"os"
	"regexp"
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
			f.Extra["tool_input"] = redactInput(fields.ToolInput)
		}
	}
	return &f
}

// credential matches the places a read's input can carry a secret: an
// authorization, cookie, token or key header; curl's -u/--user; and secret
// query or form parameters. Only the value is replaced. A read's target (the
// item, the query, the URL path) is never in these positions.
var credential = regexp.MustCompile(`(?i)` +
	`((?:authorization|proxy-authorization|cookie|x-[a-z0-9-]*(?:token|key|secret)|api-?key)\s*:\s*)(?:bearer\s+|basic\s+|token\s+)?[^\s'"\\]+` +
	`|((?:^|\s)(?:-u|--user)\s*['"]?)[^\s'"\\]+` +
	`|([?&;\s](?:access_token|token|api_key|apikey|key|secret|password|passwd|pwd)=)[^&\s'"\\]+`)

// redactInput replaces credential values in every string of a kept input.
// The input is valid JSON (checked by the caller); if it cannot be rewritten
// it is not kept at all, so a secret is never stored by mistake.
func redactInput(raw json.RawMessage) json.RawMessage {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return json.RawMessage(`{"tool_input_omitted":"unparsed"}`)
	}
	out, err := json.Marshal(redactValue(v))
	if err != nil {
		return json.RawMessage(`{"tool_input_omitted":"unparsed"}`)
	}
	return out
}

func redactValue(v any) any {
	switch x := v.(type) {
	case string:
		return credential.ReplaceAllString(x, "$1$2$3<redacted>")
	case []any:
		for i := range x {
			x[i] = redactValue(x[i])
		}
		return x
	case map[string]any:
		for k, item := range x {
			if secretKey(k) {
				x[k] = "<redacted>"
				continue
			}
			x[k] = redactValue(item)
		}
		return x
	}
	return v
}

// secretKey reports a JSON key whose value is a secret by name.
func secretKey(k string) bool {
	k = strings.ToLower(k)
	for _, s := range []string{"token", "password", "secret", "api_key", "apikey", "authorization", "cookie", "credential"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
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
