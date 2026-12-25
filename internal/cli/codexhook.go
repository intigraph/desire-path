package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// recordCodexToolUse records one Codex PostToolUse payload. It runs inside
// the hook's total time limit (see runHook) and marks the run recorded once
// the row is written. Errors carry the miss reason they are counted under.
func recordCodexToolUse(h *hookRun, raw []byte) error {
	inv, err := doIngestRaw(raw, "codex")
	if err == nil && inv != nil {
		h.markRecorded()
	}
	return err
}

// isHookPayload reports whether raw is a harness hook payload: a JSON object
// that names its hook event. Claude Code and Codex both send one.
func isHookPayload(raw []byte) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	_, ok := m["hook_event_name"]
	return ok
}

// readHookInput reads a hook's stdin up to limit bytes.
func readHookInput(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit))
	if err != nil {
		return raw, missed(missInputUnreadable, fmt.Errorf("reading stdin: %w", err))
	}
	return raw, nil
}
