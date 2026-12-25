package ingest

import (
	"encoding/json"
	"sync"

	"github.com/scbrown/desire-path/internal/redact"
	"github.com/scbrown/desire-path/internal/source"
)

var (
	policyMu sync.RWMutex
	noStore  = redact.DefaultNoStoreRule()
)

// SetNoStore replaces the no-store rule ingest applies. Until it is called the
// default rule (redact.DefaultNoStore) applies, so a caller that never reads
// configuration still withholds private tools' text.
func SetNoStore(rule redact.NoStore) {
	policyMu.Lock()
	noStore = rule
	policyMu.Unlock()
}

func currentNoStore() redact.NoStore {
	policyMu.RLock()
	defer policyMu.RUnlock()
	return noStore
}

// textKeys are the Extra keys that carry a call's input or output text.
var textKeys = []string{"tool_response", "tool_output", "tool_input", "result", "aggregated_output", "output", "stdout", "stderr"}

// withholdText applies the no-store rule. A matching call keeps its row
// (tool, session, outcome, timing) and the byte sizes of what it carried,
// but no input text, no response text and no error text.
func withholdText(fields *source.Fields, sourceName string) *source.Fields {
	pattern := currentNoStore().Match(sourceName, fields.ToolName)
	if pattern == "" {
		return fields
	}
	f := *fields
	f.Extra = make(map[string]json.RawMessage, len(fields.Extra)+4)
	for key, value := range fields.Extra {
		f.Extra[key] = value
	}
	for _, key := range textKeys {
		if value, ok := f.Extra[key]; ok {
			delete(f.Extra, key)
			f.Extra[key+"_bytes"], _ = json.Marshal(len(value))
		}
	}
	if len(f.ToolInput) > 0 && string(f.ToolInput) != "null" {
		f.Extra["tool_input_bytes"], _ = json.Marshal(len(f.ToolInput))
	}
	f.ToolInput = nil
	if f.Error != "" {
		f.Extra["error_bytes"], _ = json.Marshal(len(f.Error))
		f.Error = "error text withheld (no-store tool)"
	}
	f.Extra["no_store"], _ = json.Marshal(pattern)
	return &f
}

// redactStored runs the credential redaction pass over everything of the
// call that will be stored: the input (kept on desires and recoveries), the
// error text and every metadata value, tool_response and tool_input included.
// The count, never the matches, is recorded as redacted_credentials.
func redactStored(fields *source.Fields) *source.Fields {
	f := *fields
	total := 0
	if len(f.ToolInput) > 0 {
		out, n, ok := redact.JSON(f.ToolInput)
		if !ok {
			// Not JSON: redact it as text rather than store it unread.
			out, n = f.ToolInput, 0
			if s, m := redact.Text(string(f.ToolInput)); m > 0 {
				out, _ = json.Marshal(s)
				n = m
			}
		}
		f.ToolInput, total = out, total+n
	}
	if f.Error != "" {
		var n int
		f.Error, n = redact.Text(f.Error)
		total += n
	}
	if len(fields.Extra) > 0 {
		f.Extra = make(map[string]json.RawMessage, len(fields.Extra)+1)
		for key, value := range fields.Extra {
			out, n, ok := redact.JSON(value)
			if !ok {
				out, n = value, 0
				if s, m := redact.Text(string(value)); m > 0 {
					out, _ = json.Marshal(s)
					n = m
				}
			}
			if redact.SecretKey(key) && n == 0 && isNonEmptyString(value) {
				out, n = json.RawMessage(`"`+redact.Marker+`"`), 1
			}
			f.Extra[key] = out
			total += n
		}
	}
	if total > 0 {
		if f.Extra == nil {
			f.Extra = map[string]json.RawMessage{}
		}
		f.Extra["redacted_credentials"], _ = json.Marshal(total)
	}
	return &f
}

func isNonEmptyString(raw json.RawMessage) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && s != "" && s != redact.Marker
}
