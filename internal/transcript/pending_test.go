package transcript

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPendingRowsRoundTripAndExpire(t *testing.T) {
	dir, path := t.TempDir(), "/x/session.jsonl"
	a, b := Pending{"row-a", "toolu_../1"}, Pending{"row-b", "toolu_2"}
	for _, p := range []Pending{a, b} {
		if err := SavePending(path, dir, p); err != nil {
			t.Fatal(err)
		}
	}
	if got := LoadPending(path, dir); len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("loaded %v", got)
	}
	if got := LoadPending("/x/other.jsonl", dir); len(got) != 0 {
		t.Errorf("another transcript sees %v", got)
	}
	DropPending(path, dir, a)
	old := time.Now().Add(-2 * pendingMaxAge)
	if err := os.Chtimes(filepath.Join(pendingDir(path, dir), b.file()), old, old); err != nil {
		t.Fatal(err)
	}
	if got := LoadPending(path, dir); len(got) != 0 {
		t.Errorf("dropped or expired rows remain: %v", got)
	}
	left, _ := os.ReadDir(pendingDir(path, dir))
	if len(left) != 0 {
		t.Errorf("%d files remain", len(left))
	}
}
