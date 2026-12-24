package cli

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const failedRead = `{"tool_name":"read_file","session_id":"s1","cwd":"/fixture","error":"unknown tool"}`

// ingestInto runs one ingest against its own store and returns what a hook would
// see on stderr.
func ingestInto(t *testing.T, dir, payload string) (string, error) {
	t.Helper()
	oldCfg, oldDB, oldIn, oldErr := configPath, dbPath, os.Stdin, os.Stderr
	defer func() { configPath, dbPath, os.Stdin, os.Stderr = oldCfg, oldDB, oldIn, oldErr }()
	configPath, dbPath = filepath.Join(dir, "config.toml"), filepath.Join(dir, "ingest.db")
	pipeStdin(t, payload)
	defer os.Stdin.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	_, runErr := doIngest("claude-code")
	w.Close()
	out, _ := io.ReadAll(r)
	return string(out), runErr
}

func TestTwoStoresPushToSeparateGroups(t *testing.T) {
	resetFlags(t)
	var mu sync.Mutex
	last := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		last[r.URL.Path] = string(body)
	}))
	defer srv.Close()
	t.Setenv("DESIRE_PATH_METRICS_PUSHGATEWAY", srv.URL)
	t.Setenv("DESIRE_PATH_METRICS_PASSWORD_FILE", "")

	for _, s := range []struct {
		instance string
		dir      string
		times    int
	}{{"alpha", t.TempDir(), 3}, {"beta", t.TempDir(), 1}} {
		t.Setenv("DESIRE_PATH_METRICS_INSTANCE", s.instance)
		for i := 0; i < s.times; i++ {
			if _, err := ingestInto(t, s.dir, failedRead); err != nil {
				t.Fatal(err)
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for path, want := range map[string]string{
		"/metrics/job/desire_path/instance/alpha": "desire_path_desires_total 3\n",
		"/metrics/job/desire_path/instance/beta":  "desire_path_desires_total 1\n",
	} {
		if !strings.Contains(last[path], want) {
			t.Errorf("%s: want %q in %q", path, want, last[path])
		}
	}
}

func TestIngestIsQuietAboutMetricsWhenNoGatewayIsSet(t *testing.T) {
	resetFlags(t)
	t.Setenv("DESIRE_PATH_METRICS_PUSHGATEWAY", "")
	t.Setenv("DESIRE_PATH_METRICS_PASSWORD_FILE", "")
	if out, err := ingestInto(t, t.TempDir(), failedRead); err != nil || out != "" {
		t.Fatalf("err=%v stderr=%q", err, out)
	}
	ingestVerbose = true
	defer func() { ingestVerbose = false }()
	if out, err := ingestInto(t, t.TempDir(), failedRead); err != nil || strings.Count(out, "is unset") != 1 {
		t.Fatalf("verbose: err=%v stderr=%q", err, out)
	}
}

// A failed store write reaches the metrics step. The notice used to come out
// ahead of the real error and was shown in its place.
func TestAFailedStoreWriteStillFailsWhenNoGatewayIsSet(t *testing.T) {
	resetFlags(t)
	t.Setenv("DESIRE_PATH_METRICS_PUSHGATEWAY", "")
	t.Setenv("DESIRE_PATH_METRICS_PASSWORD_FILE", "")
	dir := t.TempDir()
	if _, err := ingestInto(t, dir, failedRead); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "ingest.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER refuse BEFORE INSERT ON invocations BEGIN SELECT RAISE(ABORT, 'refused by fixture'); END`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	out, err := ingestInto(t, dir, failedRead)
	if err == nil || !strings.Contains(err.Error(), "refused by fixture") || out != "" {
		t.Fatalf("err=%v stderr=%q", err, out)
	}
}

func TestABrokenGatewayIsStillReported(t *testing.T) {
	resetFlags(t)
	t.Setenv("DESIRE_PATH_METRICS_PUSHGATEWAY", "http://127.0.0.1:1")
	t.Setenv("DESIRE_PATH_METRICS_PASSWORD_FILE", "")
	t.Setenv("DESIRE_PATH_METRICS_INSTANCE", "alpha")
	if out, err := ingestInto(t, t.TempDir(), failedRead); err != nil || !strings.Contains(out, "gateway unreachable") {
		t.Fatalf("err=%v stderr=%q", err, out)
	}
}
