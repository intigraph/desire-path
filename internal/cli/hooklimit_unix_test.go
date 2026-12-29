//go:build unix

package cli

import (
	"bytes"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCountHookMissStopsWaitingForSlowCounter(t *testing.T) {
	codexHookEnv(t)
	path := hookMissPath()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}

	// Withhold the FIFO reader until counting returns. The writer cannot
	// finish opening the file before the counter deadline.
	done := make(chan string, 1)
	start := time.Now()
	go func() {
		var stderr bytes.Buffer
		countHookMiss(&stderr, "codex", missAdoptionAbandoned)
		done <- stderr.String()
	}()
	select {
	case msg := <-done:
		if elapsed := time.Since(start); elapsed < hookMissCountTimeLimit || !strings.Contains(msg, "counter file too slow") {
			t.Errorf("count returned after %v, stderr = %s", elapsed, msg)
		}
	case <-time.After(5 * time.Second):
		t.Error("count blocked waiting for a FIFO reader")
	}

	// Release and drain the late writer before removing the temporary file.
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var buf [256]byte
	n, err := f.Read(buf[:])
	if err != nil || !strings.HasSuffix(string(buf[:n]), " "+missAdoptionAbandoned+" codex\n") {
		t.Fatalf("late append = %q, err = %v", buf[:n], err)
	}
}
