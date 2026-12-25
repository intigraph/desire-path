package ingest

import (
	"os"
	"testing"
)

// TestMain keeps transcript cursors out of the real user cache and the
// caller's job attribution out of recorded rows.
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
	// A test run inside an agent job inherits that job's attribution.
	for _, key := range []string{"DP_AGENT", "DP_TASK", "JOB_AGENT", "JOB_TASK"} {
		os.Unsetenv(key)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
