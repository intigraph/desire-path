//go:build unix

package cli

import (
	"bytes"
	"errors"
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
	// Darwin FIFOs cannot use Go's read deadlines. Read the nonblocking
	// descriptor directly so the runtime cannot wait for readiness.
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := syscall.Close(fd); err != nil {
			t.Error(err)
		}
	}()

	var buf [256]byte
	deadline := time.Now().Add(5 * time.Second)
	for {
		n, err := syscall.Read(fd, buf[:])
		if err == nil {
			if !strings.HasSuffix(string(buf[:n]), " "+missAdoptionAbandoned+" codex\n") {
				t.Fatalf("late append = %q", buf[:n])
			}
			return
		}
		if !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EINTR) {
			t.Fatalf("reading late append: %v", err)
		}
		if !time.Now().Before(deadline) {
			t.Fatal("timed out waiting for late append")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
