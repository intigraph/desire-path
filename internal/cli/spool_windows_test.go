package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDrainWindowsReparseSwap(t *testing.T) {
	t.Setenv("USERPROFILE", t.TempDir())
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
	target := filepath.Join(t.TempDir(), "original")
	old := openWaitingCall
	t.Cleanup(func() { openWaitingCall = old })
	swapped := false
	openWaitingCall = func(name string) (*os.File, error) {
		if name != path {
			return old(name)
		}
		if err := os.Rename(path, target); err != nil {
			t.Fatal(err)
		}
		// A link back to the original would pass a target identity check.
		if err := os.Symlink(target, path); err != nil {
			if errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
				t.Skip("creating symlinks requires Windows Developer Mode or privilege")
			}
			t.Fatal(err)
		}
		swapped = true
		f, err := old(name)
		if err == nil {
			t.Error("open accepted a reparse point")
		}
		return f, err
	}
	if n, err := drainNow(t); !swapped || n != 1 || err == nil {
		t.Fatalf("swapped=%v drained=%d err=%v", swapped, n, err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("replacement link missing: %v", err)
	}
}
