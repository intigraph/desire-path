package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// defaultCodexHookBudget bounds a Codex hook's whole run inside dp. A Codex
// host may set no hook timeout at all, and a store held by another writer
// waits up to its busy timeout on every statement; neither may hold a turn.
const defaultCodexHookBudget = 3 * time.Second

// codexHookBudget is DP_CODEX_HOOK_BUDGET (a Go duration) or the default.
func codexHookBudget() time.Duration {
	if v := os.Getenv("DP_CODEX_HOOK_BUDGET"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return defaultCodexHookBudget
}

var errBudget = errors.New("time limit reached; the call is not recorded")

// failOpen runs fn within budget and always returns nil: an error, a panic or
// the time limit is reported on stderr and the hook exits 0, so the harness
// carries on with its turn. Nothing is written to stdout, which a harness may
// read as a hook decision. When the budget expires fn is abandoned; the
// process exits soon after, and SQLite rolls back any write it left open.
func failOpen(stderr io.Writer, budget time.Duration, fn func() error) error {
	done := make(chan error, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Errorf("panic: %v", r)
			}
		}()
		done <- fn()
	}()
	var err error
	select {
	case err = <-done:
	case <-time.After(budget):
		err = errBudget
	}
	if err != nil {
		fmt.Fprintf(stderr, "dp: codex hook not recorded (the turn continues): %v\n", err)
	}
	return nil
}

// recordCodexToolUse records one Codex PostToolUse payload, failing open.
func recordCodexToolUse(stderr io.Writer, raw []byte) {
	_ = failOpen(stderr, codexHookBudget(), func() error {
		_, err := doIngestRaw(raw, "codex")
		return err
	})
}
