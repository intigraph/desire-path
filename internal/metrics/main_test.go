package metrics

import (
	"os"
	"testing"
)

// TestMain drops the caller's gateway, so no test here can push to a real one
// or read its password. A test that needs a gateway starts its own server.
func TestMain(m *testing.M) {
	os.Unsetenv(EnvVar)
	os.Unsetenv(EnvPasswordFile)
	os.Exit(m.Run())
}
