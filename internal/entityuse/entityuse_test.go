package entityuse

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/scbrown/desire-path/internal/legend"
)

func TestItemIDsFollowsTranscriptRule(t *testing.T) {
	text := "see aegis-qtrj.4, aegis-ab.1x and aegis-abcdefg; " +
		"https://seeds.local/item/aegis-zz9 x-aegis-yy1 aegis-k3m.2.10. (aegis-q1)"
	got := ItemIDs(text)
	want := []string{"aegis-qtrj.4", "aegis-ab", "aegis-k3m.2.10", "aegis-q1"}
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

func TestIsQuipuRead(t *testing.T) {
	meta := func(argv0 ...string) map[string]json.RawMessage {
		b, _ := json.Marshal(argv0)
		return map[string]json.RawMessage{"command_argv0": b}
	}
	cases := []struct {
		tool string
		meta map[string]json.RawMessage
		want bool
	}{
		{"mcp__quipu__quipu_search", nil, true},
		{"mcp__homelab__quipu_ask", nil, true},
		{"mcp__quipu__quipu_knot", nil, false},
		{"mcp__quipu__quipu_import_promote", nil, false},
		{"Bash", meta("sd"), true},
		{"Bash", meta("git", "st-context"), true},
		{"Bash", meta("git"), false},
		{"exec_command", meta("curl"), true},
		{"Read", nil, false},
	}
	for _, tc := range cases {
		if got := IsQuipuRead(tc.tool, tc.meta); got != tc.want {
			t.Errorf("IsQuipuRead(%s, %v) = %v", tc.tool, tc.meta, got)
		}
	}
}

func TestJobFromMetadata(t *testing.T) {
	job, ok := JobFromMetadata(map[string]json.RawMessage{
		"shanty_agent": json.RawMessage(`"eph-task-0a1b2c"`),
		"shanty_task":  json.RawMessage(`"eph-task-aegis-x1.2"`),
	})
	if !ok || job != (Job{Seed: "aegis-x1.2", JobID: "eph-task-0a1b2c"}) {
		t.Errorf("JobFromMetadata = %+v, %v", job, ok)
	}
	if _, ok := JobFromMetadata(map[string]json.RawMessage{"shanty_agent": json.RawMessage(`"crew"`)}); ok {
		t.Error("a row with no task joined to a job")
	}
}

func TestLoadJobs(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("eph-task-1.json", `{"name":"eph-task-1","item":"aegis-a1","attempt":2,"usage":{"sessions":[{"id":"s1"},{"id":"s2"}]}}`)
	write("eph-task-2.json", `{"name":"eph-task-2","usage":{"sessions":[{"id":"s3"}]}}`)
	write("broken.json", `{`)
	jobs, err := LoadJobs(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := Job{Seed: "aegis-a1", JobID: "eph-task-1", Attempt: "2"}
	if len(jobs) != 2 || jobs["s1"] != want || jobs["s2"] != want {
		t.Errorf("LoadJobs = %+v", jobs)
	}
}

func TestExtractAndCountEmitIdsOnly(t *testing.T) {
	g := legend.Compile([]legend.Entry{
		{IRI: "http://example.test/ontology/search-api", Label: "search-api", Type: "Service"},
	})
	secret := "the response text itself"
	text := secret + " search-api calls aegis-q1 and aegis-q1 again"
	c := NewCounter()
	job := Job{Seed: "aegis-s1", JobID: "eph-task-1", Attempt: "1"}
	c.Add(job, Extract(g, text))
	c.Add(job, Extract(g, "aegis-q1"))
	rows := c.Rows()
	want := []Row{
		{Seed: "aegis-s1", JobID: "eph-task-1", Attempt: "1", Entity: "http://example.test/ontology/search-api", EntityType: "Service", How: "read", Count: 1},
		{Seed: "aegis-s1", JobID: "eph-task-1", Attempt: "1", Entity: "item:aegis-q1", EntityType: "item", How: "read", Count: 2},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows = %+v", rows)
	}
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), secret) {
		t.Error("response text reached the export")
	}
}
