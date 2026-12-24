package metrics

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeGateway keeps what a real Pushgateway keeps: a POST replaces, within the
// group named by the URL, every sample with a metric name it carries.
type fakeGateway map[string]map[string]string

func (g fakeGateway) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if g[r.URL.Path] == nil {
		g[r.URL.Path] = map[string]string{}
	}
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		name, value, _ := strings.Cut(line, " ")
		g[r.URL.Path][name] = value
	}
}

func startGateway(t *testing.T) fakeGateway {
	t.Helper()
	g := fakeGateway{}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	t.Setenv(EnvVar, srv.URL)
	t.Setenv(EnvPasswordFile, "")
	t.Setenv(EnvInstance, "")
	return g
}

func onHost(t *testing.T, name string, err error) {
	t.Helper()
	old := hostname
	hostname = func() (string, error) { return name, err }
	t.Cleanup(func() { hostname = old })
}

func total(v float64) []Sample {
	return []Sample{{Name: "desire_path_desires_total", Value: v}}
}

func TestTwoHostsKeepSeparateTotalsAndLiveness(t *testing.T) {
	g := startGateway(t)
	onHost(t, "alpha", nil)
	Report(io.Discard, "claude-code", total(18704), time.Now(), 0)
	onHost(t, "beta.example", nil)
	Report(io.Discard, "claude-code", total(2363), time.Now(), 1)
	Report(io.Discard, "claude-code", total(2363), time.Now(), 0)

	for path, want := range map[string]string{
		"/metrics/job/desire_path/instance/alpha":        "18704",
		"/metrics/job/desire_path/instance/beta.example": "2363",
	} {
		if got := g[path]["desire_path_desires_total"]; got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	for _, path := range []string{
		"/metrics/job/desire_path_producer/instance/alpha/source/claude-code",
		"/metrics/job/desire_path_producer/instance/beta.example/source/claude-code",
	} {
		if g[path]["desire_path_producer_run_timestamp_seconds"] == "" {
			t.Errorf("no liveness at %s", path)
		}
	}
	if len(g) != 4 {
		t.Errorf("expected 4 groups, got %d: %v", len(g), g)
	}
}

// The totals cover the whole store, so two agents on one host share one group.
func TestTwoSourcesOnOneHostShareTheStoreTotals(t *testing.T) {
	g := startGateway(t)
	onHost(t, "alpha", nil)
	Report(io.Discard, "claude-code", total(1), time.Now(), 0)
	Report(io.Discard, "codex", total(2), time.Now(), 0)
	if got := g["/metrics/job/desire_path/instance/alpha"]["desire_path_desires_total"]; got != "2" || len(g) != 3 {
		t.Fatalf("total=%q groups=%v", got, g)
	}
}

func TestInstanceOverrideWinsOverTheHostName(t *testing.T) {
	g := startGateway(t)
	onHost(t, "alpha", nil)
	t.Setenv(EnvInstance, "second-store")
	Report(io.Discard, "codex", total(7), time.Now(), 0)
	if g["/metrics/job/desire_path/instance/second-store"]["desire_path_desires_total"] != "7" {
		t.Fatalf("groups=%v", g)
	}
}

// No usable instance must push nothing: the shared group belongs to nobody.
func TestAnUnusableInstanceIsRefusedLoudly(t *testing.T) {
	for name, c := range map[string]struct {
		host, override string
		err            error
	}{
		"host name error":   {err: errors.New("boom")},
		"empty host name":   {},
		"slash in override": {host: "alpha", override: "a/source/b"},
		"space in host":     {host: "my laptop"},
	} {
		t.Run(name, func(t *testing.T) {
			g := startGateway(t)
			onHost(t, c.host, c.err)
			t.Setenv(EnvInstance, c.override)
			var out strings.Builder
			Report(&out, "codex", total(7), time.Now(), 0)
			if len(g) != 0 || !strings.Contains(out.String(), EnvInstance) {
				t.Fatalf("groups=%v out=%q", g, out.String())
			}
		})
	}
}

func TestAFailedIngestPushesLivenessButNoTotals(t *testing.T) {
	g := startGateway(t)
	onHost(t, "alpha", nil)
	var out strings.Builder
	Report(&out, "codex", nil, time.Now(), 1)
	p := g["/metrics/job/desire_path_producer/instance/alpha/source/codex"]
	if p["desire_path_producer_exit_status"] != "1" || len(g) != 1 || !strings.Contains(out.String(), "NOT pushed") {
		t.Fatalf("groups=%v out=%q", g, out.String())
	}
}

func TestUnsetIsQuietUnlessVerboseOrHalfConfigured(t *testing.T) {
	for name, c := range map[string]struct {
		gateway, file string
		verbose       bool
		want          string
	}{
		"unset":           {},
		"blank":           {gateway: "  "},
		"unset, verbose":  {verbose: true, want: EnvVar + " is unset"},
		"half configured": {file: "/some/secret", want: EnvPasswordFile + " is set but"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(EnvVar, c.gateway)
			t.Setenv(EnvPasswordFile, c.file)
			var out strings.Builder
			Unconfigured(&out, c.verbose)
			if Configured() || (c.want == "") != (out.Len() == 0) || !strings.Contains(out.String(), c.want) {
				t.Fatalf("configured=%v out=%q", Configured(), out.String())
			}
		})
	}
	t.Setenv(EnvVar, "http://gateway.example")
	if !Configured() {
		t.Fatal("a set gateway must count as configured")
	}
}
