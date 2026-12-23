package ingest

import (
	"os"
	"testing"
)

// TestMain keeps transcript cursors out of the real user cache.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "dp-ingest-test-home-")
	if err != nil {
		panic("cannot create an isolated HOME for the test package: " + err.Error())
	}
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		if err := os.Setenv(key, home); err != nil {
			panic("cannot isolate " + key + ": " + err.Error())
		}
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
