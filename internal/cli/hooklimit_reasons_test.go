package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
)

// An error after the invocation row was written leaves the call partly
// recorded: it is counted as partial, not by what caused it.
func TestHookErrorAfterTheRowIsPartial(t *testing.T) {
	codexHookEnv(t)
	var stderr bytes.Buffer
	err := runHook(&stderr, "claude-code", time.Second, true, func(h *hookRun) error {
		h.markInvocationStored()
		return errors.New("record desire: database is locked (5) (SQLITE_BUSY)")
	})
	if err != nil {
		t.Fatal(err)
	}
	st := hookMisses(t)
	if st.Total != 1 || st.ByReason[missPartial] != 1 {
		t.Fatalf("misses = %+v, stderr = %s", st, stderr.String())
	}
	// The same error before any row is written is still store_busy.
	if err := os.Remove(hookMissPath()); err != nil {
		t.Fatal(err)
	}
	_ = runHook(&stderr, "claude-code", time.Second, true, func(*hookRun) error {
		return errors.New("record invocation: database is locked (5) (SQLITE_BUSY)")
	})
	if st := hookMisses(t); st.Total != 1 || st.ByReason[missStoreBusy] != 1 {
		t.Fatalf("misses = %+v", st)
	}
}

// Only a network cause is remote_unreachable. An error whose text merely says
// "remote", such as the remote store's own 5xx answer, is not.
func TestRemoteUnreachableIsOnlyANetworkCause(t *testing.T) {
	withRemoteStore(t, "http://127.0.0.1:1")
	notNetwork := []error{
		errors.New("remote store (500): internal error"),
		fmt.Errorf("remote request (after 3 retries): %w", errors.New("remote store (503): Service Unavailable")),
		errors.New("decoding remote config: unexpected token"),
	}
	for _, err := range notNetwork {
		if got := classifyHookErr(err); got == missRemoteUnreachable {
			t.Errorf("classify(%v) = %q", err, got)
		}
	}
	network := []error{
		fmt.Errorf("remote request: %w", syscall.ECONNREFUSED),
		fmt.Errorf("remote request: %w", syscall.ECONNRESET),
		missed(missStoreUnavailable, fmt.Errorf("open store: %w", syscall.EHOSTUNREACH)),
	}
	for _, err := range network {
		if got := classifyHookErr(err); got != missRemoteUnreachable {
			t.Errorf("classify(%v) = %q, want %q", err, got, missRemoteUnreachable)
		}
	}
}
