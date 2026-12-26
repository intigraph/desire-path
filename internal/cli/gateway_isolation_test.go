package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/scbrown/desire-path/internal/metrics"
)

// gatewayChildEnv marks the copy of this test binary that
// TestAnInheritedGatewayIsNeverPushedTo starts.
const gatewayChildEnv = "DP_TEST_GATEWAY_CHILD"

// countingGateway is a loopback gateway that only counts requests.
func countingGateway(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { n.Add(1) }))
	t.Cleanup(srv.Close)
	return srv.URL, &n
}

// The variables have to come from outside the process, as they do on a machine
// that has a gateway configured: only then does TestMain have to clear them.
func TestAnInheritedGatewayIsNeverPushedTo(t *testing.T) {
	url, hits := countingGateway(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestGatewayChildProcess$", "-test.v")
	cmd.Env = append(os.Environ(),
		gatewayChildEnv+"=1",
		metrics.EnvVar+"="+url,
		metrics.EnvPasswordFile+"="+filepath.Join(t.TempDir(), "synthetic"),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the inherited gateway got %d requests, want 0\n%s", n, out)
	}
}

// TestGatewayChildProcess ingests once with whatever TestMain left in the
// environment, then once with a gateway of its own. The second ingest shows that
// a test can still opt in, and that the first one would have pushed.
func TestGatewayChildProcess(t *testing.T) {
	if os.Getenv(gatewayChildEnv) == "" {
		t.Skip("only runs as a child process")
	}
	for _, key := range []string{metrics.EnvVar, metrics.EnvPasswordFile} {
		if _, ok := os.LookupEnv(key); ok {
			t.Errorf("%s survived TestMain", key)
		}
	}
	ingest := func() {
		t.Helper()
		resetFlags(t)
		dir := t.TempDir()
		oldCfg, oldDB, oldIn := configPath, dbPath, os.Stdin
		defer func() { configPath, dbPath, os.Stdin = oldCfg, oldDB, oldIn }()
		configPath, dbPath = filepath.Join(dir, "config.toml"), filepath.Join(dir, "ingest.db")
		pipeStdin(t, `{"tool_name":"read_file","session_id":"s1","cwd":"/fixture","error":"unknown tool"}`)
		defer os.Stdin.Close()
		if _, err := doIngest("claude-code"); err != nil {
			t.Fatal(err)
		}
	}
	ingest()

	url, hits := countingGateway(t)
	t.Setenv(metrics.EnvVar, url)
	ingest()
	if hits.Load() == 0 {
		t.Fatal("a gateway set by the test itself got no request")
	}
}
