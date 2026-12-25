package ingest

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/redact"
	"github.com/scbrown/desire-path/internal/source"
)

// redactionStall, when set, runs at the start of every redaction pass. It is
// nil outside tests; SetRedactionStall sets it so a test can prove that a
// slow redaction pass stays inside the hook's time limit.
var redactionStall atomic.Pointer[func()]

// SetRedactionStall makes every redaction pass call stall first, and returns
// the function that removes it. For tests only.
func SetRedactionStall(stall func()) (restore func()) {
	redactionStall.Store(&stall)
	return func() { redactionStall.Store(nil) }
}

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

// CurrentNoStore returns the no-store rule ingest applies.
func CurrentNoStore() redact.NoStore { return currentNoStore() }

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
// Inputs, the field and the tool_input metadata member, get the input rules
// (redact.InputJSON, which adds key= parameters and *key members); the rest
// gets the response rules. The count, never the matches, is recorded as
// redacted_credentials.
func redactStored(fields *source.Fields) *source.Fields {
	if stall := redactionStall.Load(); stall != nil {
		(*stall)()
	}
	f := *fields
	total := 0
	if len(f.ToolInput) > 0 {
		out, n, ok := redact.InputJSON(f.ToolInput)
		if !ok {
			// Not JSON: redact it as text rather than store it unread.
			out, n = f.ToolInput, 0
			if s, m := redact.InputText(string(f.ToolInput)); m > 0 {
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
			redactJSON, redactText, secretKey := redact.JSON, redact.Text, redact.SecretKey
			if key == "tool_input" {
				redactJSON, redactText, secretKey = redact.InputJSON, redact.InputText, redact.InputSecretKey
			}
			out, n, ok := redactJSON(value)
			if !ok {
				out, n = value, 0
				if s, m := redactText(string(value)); m > 0 {
					out, _ = json.Marshal(s)
					n = m
				}
			}
			if secretKey(key) && n == 0 && isNonEmptyString(value) {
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

// PrepareInvocation applies the same privacy step IngestFields applies (the
// no-store rule, then credential redaction) to an invocation that reached
// the store by another path, such as POST /api/v1/invocations. Metadata that
// is not a JSON object cannot be inspected key by key: under no-store it is
// replaced by its size, otherwise it is redacted as one value.
func PrepareInvocation(inv *model.Invocation) {
	f := &source.Fields{ToolName: inv.ToolName, InstanceID: inv.InstanceID, ToolInput: inv.ToolInput, CWD: inv.CWD, Error: inv.Error}
	meta := prepareMetadata(f, inv.Source, inv.Metadata)
	inv.ToolInput, inv.Error, inv.Metadata = f.ToolInput, f.Error, meta
}

// PrepareDesire is PrepareInvocation for a desire, such as one posted to
// POST /api/v1/desires.
func PrepareDesire(d *model.Desire) {
	f := &source.Fields{ToolName: d.ToolName, InstanceID: d.SessionID, ToolInput: d.ToolInput, CWD: d.CWD, Error: d.Error}
	meta := prepareMetadata(f, d.Source, d.Metadata)
	d.ToolInput, d.Error, d.Metadata = f.ToolInput, f.Error, meta
}

// prepareMetadata runs withholdText and redactStored over f with meta as its
// Extra, writes the input and error text back into f and returns the new
// metadata.
func prepareMetadata(f *source.Fields, sourceName string, meta json.RawMessage) json.RawMessage {
	var extra map[string]json.RawMessage
	object := len(meta) == 0 || string(meta) == "null" || json.Unmarshal(meta, &extra) == nil
	if !object {
		// A scalar or array: carry it under a text key so both steps treat it
		// as text, then unwrap it.
		extra = map[string]json.RawMessage{"tool_response": meta}
	}
	f.Extra = extra
	out := redactStored(withholdText(f, sourceName))
	*f = *out
	if !object {
		if v, ok := out.Extra["tool_response"]; ok && len(out.Extra) == 1 {
			return v
		}
	}
	if len(out.Extra) == 0 {
		return meta
	}
	b, err := json.Marshal(out.Extra)
	if err != nil {
		return nil
	}
	return b
}
