//go:build unix

package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func symlinkPrivilegeMissing(error) bool { return false }

func TestDrainChangedEntry(t *testing.T) {
	// Bound even a blocking open with no writer. The parent owns the temporary
	// directory so it can clean up if the child has to be killed.
	if os.Getenv("DP_TEST_DRAIN_SWAP") != "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDrainChangedEntry$")
		home := t.TempDir()
		cmd.Env = append(os.Environ(), "DP_TEST_DRAIN_SWAP=1", "HOME="+home, "TMPDIR="+home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("drain with replaced entry: %v (context %v)\n%s", err, ctx.Err(), out)
		}
		return
	}
	for _, kind := range []string{"linked FIFO", "FIFO", "link to original", "different regular file"} {
		t.Run(kind, func(t *testing.T) {
			spoolEnvForTest(t)
			if rel, err := filepath.Rel(os.TempDir(), spoolPath()); err != nil || !filepath.IsLocal(rel) {
				t.Fatalf("spool escaped temporary directory: %s", spoolPath())
			}
			if err := spoolCall([]byte(failedClaudeCall("ordinary")), "claude-code"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(spoolPath(), "0"+spoolSuffix)
			if err := writeNew(path, []byte("{}")); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "target")
			old := openWaitingCall
			t.Cleanup(func() { openWaitingCall = old })
			swapped := false
			openWaitingCall = func(name string) (*os.File, error) {
				if name == path {
					if err := os.Rename(path, target); err != nil {
						t.Fatal(err)
					}
					switch kind {
					case "linked FIFO":
						target += ".fifo"
						if err := syscall.Mkfifo(target, 0o600); err != nil {
							t.Fatal(err)
						}
						fallthrough
					case "link to original":
						if err := os.Symlink(target, path); err != nil {
							t.Fatal(err)
						}
					case "FIFO":
						if err := syscall.Mkfifo(path, 0o600); err != nil {
							t.Fatal(err)
						}
					case "different regular file":
						if err := writeNew(path, []byte("{}")); err != nil {
							t.Fatal(err)
						}
					}
					swapped = true
				}
				return old(name)
			}
			if n, err := drainNow(t); !swapped || n != 1 || err == nil {
				t.Fatalf("swapped=%v drained=%d err=%v", swapped, n, err)
			}
			if inv, _ := rowsOf(t); len(inv) != 1 {
				t.Fatalf("stored %d calls, want one", len(inv))
			}
			if _, err := os.Lstat(path); err != nil {
				t.Fatalf("replacement removed: %v", err)
			}
		})
	}
}
