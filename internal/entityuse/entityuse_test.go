package entityuse

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/legend"
	"github.com/scbrown/desire-path/internal/readuse"
)

// testUse is a synthetic deployment: none of these names are dp defaults.
func testUse(t *testing.T) *readuse.Classifier {
	t.Helper()
	c, err := readuse.New(&config.EntityUse{
		Enabled:      true,
		TaskPrefixes: []string{"job-", "review-"},
		ItemPattern:  `proj-[a-z0-9]{2,6}(?:\.[0-9]+)*`,
		ReadTools:    []string{"mcp__*quipu*"},
		WriteTools:   []string{"*knot*", "*import*"},
		ReadCommands: []string{"readprog show", "curl"},
		JobRecord:    config.JobRecordFields{JobID: "name", Seed: "item", Attempt: "attempt", Sessions: "usage.sessions[].id"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestItemIDsWithoutPatternFindsNothing(t *testing.T) {
	if got := ItemIDs(nil, "proj-q1"); got != nil {
		t.Errorf("ItemIDs(nil) = %q", got)
	}
}

func TestItemIDsAppliesBoundaryRule(t *testing.T) {
	text := "see proj-qtrj.4, proj-ab.1x and proj-abcdefg; " +
		"https://tracker.test/item/proj-zz9 x-proj-yy1 proj-k3m.2.10. (proj-q1)"
	got := ItemIDs(testUse(t).ItemPattern(), text)
	want := []string{"proj-qtrj.4", "proj-ab", "proj-k3m.2.10", "proj-q1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ItemIDs = %q, want %q", got, want)
	}
}

func TestResponseTextShapes(t *testing.T) {
	cases := map[string]string{
		`"plain"`:                         "plain",
		`{"stdout":"out","stderr":"err"}`: "out\nerr",
		`[{"type":"text","text":"a"},{"type":"text","text":"b"}]`: "a\nb",
		`{"content":[{"type":"text","text":"c"}]}`:                "c",
		`{"file":{"content":"f"}}`:                                "f",
		`42`:                                                      "",
	}
	for raw, want := range cases {
		if got := ResponseText(json.RawMessage(raw)); got != want {
			t.Errorf("ResponseText(%s) = %q, want %q", raw, got, want)
		}
	}
}

func TestIsReadUsesSharedClassifier(t *testing.T) {
	meta := func(command string, argv0 ...string) map[string]json.RawMessage {
		b, _ := json.Marshal(argv0)
		in, _ := json.Marshal(map[string]string{"command": command})
		return map[string]json.RawMessage{"command_argv0": b, "tool_input": in}
	}
	c := testUse(t)
	cases := []struct {
		tool string
		meta map[string]json.RawMessage
		want bool
	}{
		{"mcp__quipu__quipu_search", nil, true},
		{"mcp__homelab__quipu_ask", nil, true},
		{"mcp__quipu__quipu_knot", nil, false},
		{"mcp__quipu__quipu_import_promote", nil, false},
		{"Bash", meta("readprog show proj-x1", "readprog"), true},
		{"Bash", meta(`curl "$Q/search?q=x"`, "curl"), true},
		{"Bash", meta(`git log && curl "$Q/search?q=x"`, "git", "curl"), false},
		{"Bash", meta(`curl -X GET "$Q/search" -d x`, "curl"), false},
		{"Bash", meta(`curl -X POST "$Q/import" -d @f`, "curl"), false},
		{"Bash", meta("git status", "git"), false},
		{"Bash", map[string]json.RawMessage{"command_argv0": json.RawMessage(`["readprog"]`)}, false},
		{"Read", nil, false},
	}
	for _, tc := range cases {
		if got := IsRead(c, tc.tool, tc.meta); got != tc.want {
			t.Errorf("IsRead(%s, %v) = %v", tc.tool, tc.meta, got)
		}
		if IsRead(readuse.Default(), tc.tool, tc.meta) {
			t.Errorf("default classifier called %s a read", tc.tool)
		}
	}
}

func TestJobFromMetadata(t *testing.T) {
	c := testUse(t)
	job, ok := JobFromMetadata(map[string]json.RawMessage{
		"job_agent": json.RawMessage(`"job-0a1b2c"`),
		"job_task":  json.RawMessage(`"job-proj-x1.2"`),
	}, c)
	if !ok || job != (Job{Seed: "proj-x1.2", JobID: "job-0a1b2c"}) {
		t.Errorf("JobFromMetadata = %+v, %v", job, ok)
	}
	if _, ok := JobFromMetadata(map[string]json.RawMessage{"job_agent": json.RawMessage(`"crew"`)}, c); ok {
		t.Error("a row with no task joined to a job")
	}
	// An empty job id, or a task that is only a prefix, is not a job.
	for _, meta := range []string{
		`{"job_task":"job-proj-x1"}`,
		`{"job_agent":"","job_task":"job-proj-x1"}`,
		`{"job_agent":"  ","job_task":"job-proj-x1"}`,
		`{"job_agent":"job-0a1b2c","job_task":"job-"}`,
		`{"job_agent":"job-0a1b2c","job_task":""}`,
	} {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(meta), &m); err != nil {
			t.Fatal(err)
		}
		if job, ok := JobFromMetadata(m, c); ok {
			t.Errorf("JobFromMetadata(%s) = %+v, want no job", meta, job)
		}
	}
	// Without prefixes configured, the task is the seed.
	job, ok = JobFromMetadata(map[string]json.RawMessage{
		"job_agent": json.RawMessage(`"job-0a1b2c"`),
		"job_task":  json.RawMessage(`"job-proj-x1"`),
	}, readuse.Default())
	if !ok || job.Seed != "job-proj-x1" {
		t.Errorf("default seed = %q, %v", job.Seed, ok)
	}
}

func TestLoadJobsConfiguredPaths(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("job-1.json", `{"name":"job-1","item":"proj-a1","attempt":2,"usage":{"sessions":[{"id":"s1"},{"id":"s2"}]}}`)
	write("job-2.json", `{"name":"job-2","usage":{"sessions":[{"id":"s3"}]}}`)
	write("job-3.json", `{"name":"","item":"proj-a3","usage":{"sessions":[{"id":"s4"}]}}`)
	write("job-4.json", `{"item":"proj-a4","usage":{"sessions":[{"id":"s5"}]}}`)
	write("broken.json", `{`)
	jobs, err := LoadJobs(dir, testUse(t))
	if err != nil {
		t.Fatal(err)
	}
	want := Job{Seed: "proj-a1", JobID: "job-1", Attempt: "2"}
	if len(jobs) != 2 || jobs["s1"] != want || jobs["s2"] != want {
		t.Errorf("LoadJobs = %+v", jobs)
	}
}

func TestLoadJobsDefaultPaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"job_id":"j","seed":"s","attempt":"1","sessions":["x","y"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	jobs, err := LoadJobs(dir, readuse.Default())
	if err != nil {
		t.Fatal(err)
	}
	want := Job{Seed: "s", JobID: "j", Attempt: "1"}
	if len(jobs) != 2 || jobs["x"] != want || jobs["y"] != want {
		t.Errorf("LoadJobs = %+v", jobs)
	}
}

func TestRowsTiebreakOnAttemptAndType(t *testing.T) {
	c := NewCounter()
	c.Add(Job{Seed: "s", JobID: "j", Attempt: "2"}, []Entity{{ID: "e", Type: "b"}})
	c.Add(Job{Seed: "s", JobID: "j", Attempt: "1"}, []Entity{{ID: "e", Type: "b"}, {ID: "e", Type: "a"}})
	var got []string
	for _, r := range c.Rows() {
		got = append(got, r.Attempt+r.EntityType)
	}
	if want := []string{"1a", "1b", "2b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("row order = %v, want %v", got, want)
	}
}

func TestExtractAndCountEmitIdsOnly(t *testing.T) {
	g := legend.Compile([]legend.Entry{
		{IRI: "http://example.test/ontology/search-api", Label: "search-api", Type: "Service"},
	})
	secret := "the response text itself"
	text := secret + " search-api calls proj-q1 and proj-q1 again"
	items := testUse(t).ItemPattern()
	c := NewCounter()
	job := Job{Seed: "proj-s1", JobID: "job-1", Attempt: "1"}
	c.Add(job, Extract(g, items, text))
	c.Add(job, Extract(g, items, "proj-q1"))
	rows := c.Rows()
	want := []Row{
		{Seed: "proj-s1", JobID: "job-1", Attempt: "1", Entity: "http://example.test/ontology/search-api", EntityType: "Service", How: "read", Count: 1},
		{Seed: "proj-s1", JobID: "job-1", Attempt: "1", Entity: "item:proj-q1", EntityType: "item", How: "read", Count: 2},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows = %+v", rows)
	}
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), secret) {
		t.Error("response text reached the export")
	}
}
