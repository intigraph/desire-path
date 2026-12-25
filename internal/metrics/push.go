// Package metrics reports what desire-path has actually DONE, to a Pushgateway.
//
// WHY PUSHED AND NOT SCRAPED. `dp` is a CLI. `dp ingest` runs once per tool call
// and exits; there is no process alive for Prometheus to scrape, and the service
// name the server would answer on returns 404 because nothing deploys it today.
// `dp serve` exists in internal/server and promhttp would be the right answer the
// moment it IS deployed — but adding an endpoint to a binary nobody runs would
// produce a metric nobody can read, which is the shape this is meant to end.
//
// WHY THE STORE'S TOTALS AND NOT A PER-RUN COUNT. A Pushgateway REPLACES a job's
// samples on every push. So a short-lived CLI pushing "I did 1 ingest" would sit
// at a flat 1 forever, no matter how much work happened — a metric that looks
// alive and cannot move is worse than none, and it is exactly the up=1-while-dead
// shape aegis-wou8k exists to close. What moves is the STORE: total desires,
// unique paths, the rolling windows. Those are cumulative facts about work done,
// they are the numbers `dp stats` already reports to a human, and the difference
// between two readings is real work.
//
// TWO GROUPS, following creel (creel/docs/metrics.md). A gap in a pushed series
// has two causes that are identical at the gateway — the producer died, or it ran
// and had nothing to say:
//
//	desire_path_producer  every ingest, unconditionally: timestamp, duration,
//	                      exit status, grouped by instance and source. Stale =>
//	                      nothing is ingesting (per host and agent).
//	desire_path           only on success: the store totals, grouped by instance.
//	                      Stale with a fresh producer => ingests are running and
//	                      storing nothing.
//
// INSTANCE IS A GROUPING KEY ON BOTH GROUPS. Every host has its own store, so the
// totals are facts about ONE store, not about the fleet. Without the key, two
// hosts pushing to one gateway replace each other and the gauge flaps between two
// unrelated stores. The producer group needs it as well: two hosts running the
// same agent would otherwise share one liveness series, and a dead host would be
// hidden by a live one. The value is the host name, or EnvInstance when set.
//
// SOURCE IS A GROUPING KEY, NOT A BODY LABEL, AND THAT IS LOAD-BEARING. A POST to
// the gateway replaces every sample sharing a metric NAME within the group, so two
// sources writing the same metric name into one group destroy each other: measured
// on the live gateway, pushing {source="claude-code"} then {source="codex"} left
// ONLY codex. There are four source plugins (claude-code, codex, cursor, kiro), so
// that is the ordinary case. Putting source in the URL grouping key gives each its
// own group and both survive — also measured. It additionally keeps the series
// identity stable per source, which matters because a churning label defeats an
// alert's `for:` clock (aegis-m8omn).
//
// FAILS OPEN, LOUDLY. A missing credential or an unreachable gateway must never
// fail an ingest — the ingest is the point and the metric is the observation of
// it. Every path returns a reason and none is fatal, but none is silent either: a
// metrics pipeline that quietly does nothing is the thing being guarded against.
//
// UNSET IS NOT A FAILURE. With no gateway configured, metrics are off by choice
// and Report prints nothing unless asked (dp ingest --verbose). Ingest runs on
// every tool call, so a notice here lands in front of the user each time, and on a
// failed ingest it came out BEFORE the real error and was shown in its place. A
// password file with no gateway is a half-finished setup and is still reported.
//
// Configure with DESIRE_PATH_METRICS_PUSHGATEWAY=http://[user[:pass]@]host[:port].
// The credential arrives at run time and is never written to the repo.
//
// PREFER THE CREDENTIAL FILE. Put the username in the URL and the password in a
// file named by DESIRE_PATH_METRICS_PASSWORD_FILE:
//
//	DESIRE_PATH_METRICS_PUSHGATEWAY=http://someuser@gateway.example
//	DESIRE_PATH_METRICS_PASSWORD_FILE=/path/to/secret
//
// Then the gateway URL is not a secret and can be set by configuration
// management in the clear, while the password never enters a process
// environment — where it would be readable to anything that can see the
// environment of the process, and would be copied into every child of it. The
// inline `user:pass@` form still works so existing setups keep running.
package metrics

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

// EnvVar names the gateway. Unset means metrics are off, which is a supported
// configuration and not an error.
const EnvVar = "DESIRE_PATH_METRICS_PUSHGATEWAY"

// EnvPasswordFile names a file holding the basic-auth password, so the secret
// never has to be inlined into the gateway URL and therefore never has to sit in
// a process environment. The username still comes from the URL's userinfo, which
// is not a secret. When this is set and readable it WINS over any inline
// password; the inline form still works so existing configurations keep running.
const EnvPasswordFile = "DESIRE_PATH_METRICS_PASSWORD_FILE"

// EnvInstance overrides the instance grouping key. Set it when the host name is
// not stable or not unique, or when one host pushes from more than one store: two
// stores with the same instance replace each other's totals.
const EnvInstance = "DESIRE_PATH_METRICS_INSTANCE"

const (
	jobSamples  = "desire_path"
	jobProducer = "desire_path_producer"
	timeout     = 10 * time.Second
)

// Sample is one metric line.
type Sample struct {
	Name   string
	Labels map[string]string
	Value  float64
}

func escape(v string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ")
	return r.Replace(v)
}

// Exposition renders Prometheus text format. Labels are sorted so the output is
// deterministic, and every label value is escaped — an unescaped newline in a
// label would let one sample forge another, since the format is line-oriented.
func Exposition(samples []Sample) string {
	var b strings.Builder
	for _, s := range samples {
		if len(s.Labels) == 0 {
			fmt.Fprintf(&b, "%s %g\n", s.Name, s.Value)
			continue
		}
		keys := make([]string, 0, len(s.Labels))
		for k := range s.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			// %s and NOT %q: escape() has already done it, and %q would escape
			// the escapes — measured, a quoted label came out as \\\" (caught by
			// TestAQuoteInALabelIsEscaped, which is why it is written against the
			// exact bytes rather than "contains a backslash").
			parts = append(parts, fmt.Sprintf(`%s="%s"`, k, escape(s.Labels[k])))
		}
		fmt.Fprintf(&b, "%s{%s} %g\n", s.Name, strings.Join(parts, ","), s.Value)
	}
	return b.String()
}

// passwordFromFile reads the basic-auth password from EnvPasswordFile. It returns
// ("", "") when the variable is unset, which means "use whatever the URL carries"
// and is a supported configuration.
//
// The trailing newline is trimmed. That is not a nicety: every ordinary way of
// writing a secret to a file (`echo`, an editor, most config-management modules)
// leaves one, and a password with a stray "\n" fails auth with a 401 that reads
// exactly like a wrong password -- sending the reader to rotate a credential that
// was correct all along.
func passwordFromFile() (string, string) {
	path := strings.TrimSpace(os.Getenv(EnvPasswordFile))
	if path == "" {
		return "", ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Sprintf("%s is set to %q but cannot be read (%v) -- nothing pushed", EnvPasswordFile, path, err)
	}
	pw := strings.TrimRight(string(b), "\r\n")
	if pw == "" {
		return "", fmt.Sprintf("%s (%s) is empty -- nothing pushed", EnvPasswordFile, path)
	}
	return pw, ""
}

// Push sends one job's exposition to the gateway. It never returns a fatal
// error; the string is the reason, for the caller to print.
func Push(job, body, gateway string, grouping map[string]string) (bool, string) {
	gateway = strings.TrimSpace(gateway)
	if gateway == "" {
		return false, EnvVar + " is unset — nothing pushed (set it to enable metrics)"
	}
	u, err := url.Parse(gateway)
	if err != nil || u.Host == "" {
		return false, fmt.Sprintf("%s is not a usable URL (%v) — nothing pushed", EnvVar, err)
	}
	// GROUPING KEY, not a body label — see the package comment. Sorted so the URL
	// is deterministic; PathEscape because a source name reaches this from config.
	path := strings.TrimRight(u.Path, "/") + "/metrics/job/" + url.PathEscape(job)
	gkeys := make([]string, 0, len(grouping))
	for k := range grouping {
		gkeys = append(gkeys, k)
	}
	sort.Strings(gkeys)
	for _, k := range gkeys {
		path += "/" + url.PathEscape(k) + "/" + url.PathEscape(grouping[k])
	}
	target := &url.URL{
		Scheme: u.Scheme,
		Host:   u.Host,
		Path:   path,
	}
	if target.Scheme == "" {
		target.Scheme = "http"
	}
	req, err := http.NewRequest(http.MethodPost, target.String(), strings.NewReader(body))
	if err != nil {
		return false, fmt.Sprintf("cannot build request for job=%s: %v", job, err)
	}
	req.Header.Set("Content-Type", "text/plain; version=0.0.4")
	if u.User != nil {
		pw, _ := u.User.Password()
		if fromFile, why := passwordFromFile(); why != "" {
			// Non-fatal by the package contract, but never silent: a metrics
			// pipeline that quietly stops authenticating is the thing being
			// guarded against.
			return false, why
		} else if fromFile != "" {
			pw = fromFile
		}
		req.SetBasicAuth(u.User.Username(), pw)
	}
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return false, fmt.Sprintf("gateway unreachable for job=%s: %v", job, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		// The gateway ANSWERED and refused: auth, or a malformed body. Naming the
		// status separates "fix your credential" from "fix your exposition"; a bare
		// "push failed" sends the reader to neither.
		return false, fmt.Sprintf("gateway refused job=%s: HTTP %d", job, resp.StatusCode)
	}
	return true, fmt.Sprintf("pushed job=%s (%d)", job, resp.StatusCode)
}

// Configured reports whether a gateway is set. When it is not, there is nothing
// to push and no reason to compute the store totals.
func Configured() bool {
	return strings.TrimSpace(os.Getenv(EnvVar)) != ""
}

// Unconfigured says why nothing will be pushed when no gateway is set. The plain
// unset state is worth saying only when verbose; half a configuration always is.
func Unconfigured(w io.Writer, verbose bool) {
	if strings.TrimSpace(os.Getenv(EnvPasswordFile)) != "" {
		fmt.Fprintf(w, "metrics: %s is set but %s is not — nothing pushed\n", EnvPasswordFile, EnvVar)
		return
	}
	if verbose {
		fmt.Fprintf(w, "metrics: %s is unset — nothing pushed (set it to enable metrics)\n", EnvVar)
	}
}

// hostname is replaced in tests.
var hostname = os.Hostname

// instance names the store these numbers describe. It refuses rather than guess:
// a push with no instance would land in the shared group and overwrite another
// host's numbers. The character set is limited because the value becomes a URL
// path segment, where a slash would change the grouping key.
func instance() (string, string) {
	from := EnvInstance
	v := strings.TrimSpace(os.Getenv(EnvInstance))
	if v == "" {
		from = "the host name"
		h, err := hostname()
		if err != nil {
			return "", fmt.Sprintf("cannot read the host name (%v) — nothing pushed (set %s)", err, EnvInstance)
		}
		v = strings.TrimSpace(h)
	}
	if v == "" {
		return "", fmt.Sprintf("the host name is empty — nothing pushed (set %s)", EnvInstance)
	}
	for _, c := range v {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._:-", c)
		if !ok {
			return "", fmt.Sprintf("%s %q may hold only letters, digits and . _ : - — nothing pushed (set %s)", from, v, EnvInstance)
		}
	}
	return v, ""
}

// Report pushes one ingest's producer liveness and, on success, the store
// totals. Never fatal; every outcome is printed to w. Call it only when
// Configured.
func Report(w io.Writer, source string, totals []Sample, started time.Time, status int) {
	gateway := os.Getenv(EnvVar)
	now := time.Now()

	inst, why := instance()
	if why != "" {
		fmt.Fprintf(w, "metrics: %s\n", why)
		return
	}

	// Unconditional: its whole job is to separate "did not run" from "ran and
	// stored nothing". `source` and `instance` are GROUPING KEYS, so each agent on
	// each host keeps its own liveness series instead of clobbering the others.
	_, why = Push(jobProducer, Exposition([]Sample{
		{Name: "desire_path_producer_run_timestamp_seconds", Value: float64(now.UnixMilli()) / 1000},
		{Name: "desire_path_producer_duration_seconds", Value: now.Sub(started).Seconds()},
		{Name: "desire_path_producer_exit_status", Value: float64(status)},
	}), gateway, map[string]string{"instance": inst, "source": source})
	fmt.Fprintf(w, "metrics: %s\n", why)

	if status != 0 {
		fmt.Fprintf(w, "metrics: ingest failed — store totals NOT pushed "+
			"(the producer group carries the failure)\n")
		return
	}
	// The totals cover this store's WHOLE `desires` table (store.Stats is an
	// unfiltered COUNT), so they carry NO source: one group per store.
	_, why = Push(jobSamples, Exposition(totals), gateway, map[string]string{"instance": inst})
	fmt.Fprintf(w, "metrics: %s\n", why)
}
