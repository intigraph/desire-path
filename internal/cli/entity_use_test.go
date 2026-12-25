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
	add("1", "job-session", "mcp__quipu__quipu_search", `{"tool_response":[{"type":"text","text":"`+secret+` search-api and aegis-q1"}]}`)
	add("2", "job-session", "Bash", `{"command_argv0":["sd"],"tool_response":{"stdout":"aegis-q1 again","stderr":""}}`)
	add("3", "new-session", "mcp__quipu__quipu_ask", `{"shanty_agent":"eph-task-9","shanty_task":"eph-task-aegis-s2","tool_response":"search-api"}`)
	add("4", "crew-session", "mcp__quipu__quipu_ask", `{"tool_response":"search-api"}`)
	add("5", "job-session", "mcp__quipu__quipu_knot", `{"tool_response":"search-api"}`)
	s.Close()

	jobs := filepath.Join(dir, "jobs")
	if err := os.Mkdir(jobs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jobs, "eph-task-1.json"), []byte(`{"name":"eph-task-1","item":"aegis-s1","attempt":1,"usage":{"sessions":[{"id":"job-session"}]}}`), 0o600); err != nil {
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
		rootCmd.SetArgs([]string{"entity-use", "--db", dbFile, "--jobs", jobs, "--gazetteer", gaz})
		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("entity-use: %v", err)
		}
	})
	want := strings.Join([]string{
		"seed\tjob_id\tattempt\tentity\tentity_type\thow\tcount",
		"aegis-s1\teph-task-1\t1\thttp://example.test/ontology/search-api\tService\tread\t1",
		"aegis-s1\teph-task-1\t1\titem:aegis-q1\titem\tread\t2",
		"aegis-s2\teph-task-9\t\thttp://example.test/ontology/search-api\tService\tread\t1",
	}, "\n") + "\n"
	if output != want {
		t.Errorf("output:\n%s\nwant:\n%s", output, want)
	}
	if strings.Contains(output+stderr.String(), secret) {
		t.Error("response text reached the output")
	}
	if !strings.Contains(stderr.String(), "3 joined to 2 jobs, 1 unjoined") {
		t.Errorf("summary: %s", stderr.String())
	}
}
