package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/legend"
	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/store"
)

func TestEntityUseCmdEmitsIdsAndCountsOnly(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "dp.db")
	s, err := store.New(dbFile)
	if err != nil {
		t.Fatal(err)
	}
	const secret = "private response prose"
	add := func(id, session, tool, meta string) {
		inv := model.Invocation{ID: id, Source: "claude-code", InstanceID: session, ToolName: tool, Timestamp: time.Now(), Metadata: []byte(meta)}
		if err := s.RecordInvocation(context.Background(), inv); err != nil {
			t.Fatal(err)
		}
	}
	add("1", "job-session", "mcp__quipu__quipu_search", `{"tool_response":[{"type":"text","text":"`+secret+` search-api and proj-q1"}]}`)
	add("2", "job-session", "Bash", `{"command_argv0":["readprog"],"tool_input":{"command":"readprog show proj-q1"},"tool_response":{"stdout":"proj-q1 again","stderr":""}}`)
	add("6", "job-session", "Bash", `{"command_argv0":["readprog"],"tool_input":{"command":"readprog create proj-q1"},"tool_response":{"stdout":"search-api proj-q1","stderr":""}}`)
	add("3", "new-session", "mcp__quipu__quipu_ask", `{"job_agent":"job-9","job_task":"job-proj-s2","tool_response":"search-api"}`)
	add("4", "crew-session", "mcp__quipu__quipu_ask", `{"tool_response":"search-api"}`)
	add("5", "job-session", "mcp__quipu__quipu_knot", `{"tool_response":"search-api"}`)
	// Recorded attribution wins over the --jobs join for the same session.
	add("7", "job-session", "mcp__quipu__quipu_ask", `{"job_agent":"job-7","job_task":"job-proj-s7","tool_response":"search-api"}`)
	// An empty job id is not a job, recorded or in a job record.
	add("8", "nameless-session", "mcp__quipu__quipu_ask", `{"job_agent":"","job_task":"job-proj-s8","tool_response":"search-api"}`)
	s.Close()

	jobs := filepath.Join(dir, "jobs")
	if err := os.Mkdir(jobs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jobs, "job-1.json"), []byte(`{"name":"job-1","item":"proj-s1","attempt":1,"usage":{"sessions":[{"id":"job-session"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jobs, "job-2.json"), []byte(`{"name":"","item":"proj-s8","attempt":1,"usage":{"sessions":[{"id":"nameless-session"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	oldCfg := configPath
	configPath = filepath.Join(dir, "config.toml")
	t.Cleanup(func() { configPath = oldCfg })
	run := func(args ...string) error {
		rootCmd.SetArgs(append([]string{"entity-use", "--db", dbFile, "--jobs", jobs, "--gazetteer", filepath.Join(dir, "gazetteer.json")}, args...))
		return rootCmd.Execute()
	}
	// Off by default.
	if err := run(); err == nil || !strings.Contains(err.Error(), "entity-use is off") {
		t.Fatalf("entity-use with no config: %v", err)
	}
	if _, ok, _ := readExportMark(dbFile); ok {
		t.Fatal("an export that did not run wrote the export mark")
	}
	if err := os.WriteFile(configPath, []byte(`[entity_use]
enabled = true
task_prefixes = ["job-"]
item_pattern = 'proj-[a-z0-9]{2,6}(?:\.[0-9]+)*'
read_tools = ["mcp__*quipu*"]
write_tools = ["*knot*"]
read_commands = ["readprog show"]

[entity_use.job_record]
job_id = "name"
seed = "item"
attempt = "attempt"
sessions = "usage.sessions[].id"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	gaz := filepath.Join(dir, "gazetteer.json")
	if err := legend.Write(gaz, legend.File{Generated: time.Now(), Entries: []legend.Entry{{IRI: "http://example.test/ontology/search-api", Label: "search-api", Type: "Service"}}}); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	rootCmd.SetErr(&stderr)
	defer rootCmd.SetErr(nil)
	output := captureStdout(t, func() {
		if err := run(); err != nil {
			t.Fatalf("entity-use: %v", err)
		}
	})
	want := strings.Join([]string{
		"seed\tjob_id\tattempt\tentity\tentity_type\thow\tcount",
		"proj-s1\tjob-1\t1\thttp://example.test/ontology/search-api\tService\tread\t1",
		"proj-s1\tjob-1\t1\titem:proj-q1\titem\tread\t2",
		"proj-s2\tjob-9\t\thttp://example.test/ontology/search-api\tService\tread\t1",
		"proj-s7\tjob-7\t\thttp://example.test/ontology/search-api\tService\tread\t1",
	}, "\n") + "\n"
	if output != want {
		t.Errorf("output:\n%s\nwant:\n%s", output, want)
	}
	if strings.Contains(output+stderr.String(), secret) {
		t.Error("response text reached the output")
	}
	if !strings.Contains(stderr.String(), "4 joined to 3 jobs, 2 unjoined") {
		t.Errorf("summary: %s", stderr.String())
	}
	// The finished export marks how far it read, for dp prune.
	mark, ok, err := readExportMark(dbFile)
	if err != nil || !ok {
		t.Fatalf("export mark: %v, %v", ok, err)
	}
	if mark.SchemaVersion == 0 {
		t.Error("export mark has no schema version, so dp prune would refuse it")
	}
	if mark.MaxRowID != 8 || time.Since(mark.Until) > time.Minute {
		t.Errorf("export mark = %+v, want rowid 8 and about now", mark)
	}
}
