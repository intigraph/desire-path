package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/scbrown/desire-path/internal/source"
)

// hookWriteReserve is the part of the hook's time limit kept for writing the
// row after the wait for a Codex rollout record. A record that is late is
// then written with an unknown outcome instead of being missed altogether.
const hookWriteReserve = 300 * time.Millisecond

// fitCodexRolloutWait shortens the rollout wait so it ends inside the limit.
func fitCodexRolloutWait(h *hookRun, limit time.Duration) {
	left := time.Until(h.limitStart().Add(limit)) - hookWriteReserve
	if left < 0 {
		left = 0
	}
	if left < source.CodexRolloutWait {
		source.CodexRolloutWait = left
	}
}

// recordCodexToolUse records one Codex PostToolUse payload. It runs inside
// the hook's total time limit (see runHook) and marks the run recorded once
// the row is written. Errors carry the miss reason they are counted under.
func recordCodexToolUse(h *hookRun, limit time.Duration, raw []byte) error {
	if spoolOn() {
		err := spoolCall(raw, "codex")
		if err == nil {
			h.markRecorded()
		}
		return err
	}
	fitCodexRolloutWait(h, limit)
	inv, err := doIngestHook(h, raw, "codex", time.Now())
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
