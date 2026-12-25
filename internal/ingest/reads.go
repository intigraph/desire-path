package ingest

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/scbrown/desire-path/internal/readuse"
	"github.com/scbrown/desire-path/internal/source"
)

// maxReadInputBytes bounds a kept input. Read inputs are small (a query or a
// command line); anything larger is recorded as omitted rather than stored.
const maxReadInputBytes = 64 << 10

// reads is the read classifier ingest uses. The CLI sets it from the
// [entity_use] configuration; the neutral default classifies no call as a
// read.
var reads = readuse.Default()

// SetReadUse sets the read classifier; nil restores the default.
func SetReadUse(c *readuse.Classifier) {
	if c == nil {
		c = readuse.Default()
	}
	reads = c
}

// readEvidence copies fields and adds, in metadata only:
//
//   - job_agent and job_task, from the configured environment variables of
//     the hook process, so a row names the job and task it came from;
//   - tool_input, for Quipu reads only (the shared classifier), so the read's
//     target is not lost, and only when the store is local (local is false
//     for a remote store, where the row would be sent to dp serve).
//
// Every other call's input is still dropped.
func readEvidence(fields *source.Fields, local bool) *source.Fields {
	agent, task := reads.Attribution()
	var argv0 []string
	if raw, ok := fields.Extra["command_argv0"]; ok {
		_ = json.Unmarshal(raw, &argv0)
	}
	keep := local && len(fields.ToolInput) > 0 && string(fields.ToolInput) != "null" && reads.IsRead(fields.ToolName, argv0, fields.ToolInput)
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
		f.Extra["job_agent"], _ = json.Marshal(agent)
	}
	if task != "" {
		f.Extra["job_task"], _ = json.Marshal(task)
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
// authorization, cookie, private-token, token or key header; curl's -u/--user,
// -b/--cookie and --oauth2-bearer; and secret query or form parameters, bare
// or quoted. Only the value is replaced. A read's target (the item, the query,
// the URL path) is never in these positions.
var credential = regexp.MustCompile(`(?i)` +
	`((?:authorization|proxy-authorization|cookie|private-token|[a-z0-9-]*-(?:token|key|secret)|api-?key)\s*:\s*)(?:bearer\s+|basic\s+|token\s+)?[^\s'"\\;]+(?:;\s*[^\s'"\\;]+)*;?` +
	`|((?:^|\s)(?:-u|--user|-b|--cookie|--oauth2-bearer)(?:\s+|=)?)(?:'[^']*'|"[^"]*"|[^\s'"\\]+)` +
	`|([?&;\s'"](?:access_token|private_token|token|api_key|apikey|key|secret|password|passwd|pwd)=)[^&\s'"\\]+`)

// jsonCredential matches a JSON string member with a secret key written
// inside a string, such as the body of curl -d '{"token":"..."}', escaped
// quotes included. Group 1 runs up to the value's opening quote.
var jsonCredential = regexp.MustCompile(`(?i)` +
	`(\\?"[a-z0-9_-]*(?:token|password|passwd|secret|authorization|cookie|credential|key)\\?"\s*:\s*\\?")(?:[^"\\]|\\[^"])*`)

// userinfo matches the user:password part of a URL.
var userinfo = regexp.MustCompile(`(://)[^/\s@'"\\]+@`)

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
		x = jsonCredential.ReplaceAllString(x, "${1}<redacted>")
		x = userinfo.ReplaceAllString(x, "${1}<redacted>@")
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
	for _, s := range []string{"token", "password", "passwd", "secret", "api_key", "apikey", "authorization", "cookie", "credential"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	return strings.HasSuffix(k, "key")
}
