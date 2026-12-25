package readuse

import (
	"encoding/json"
	"testing"

	"github.com/scbrown/desire-path/internal/config"
)

func TestDefaultIsNeutral(t *testing.T) {
	c := Default()
	if c.Enabled {
		t.Error("export enabled by default")
	}
	if c.ItemPattern() != nil {
		t.Error("an item pattern by default")
	}
	for _, name := range []string{"mcp__quipu__quipu_search", "Bash"} {
		if c.IsRead(name, []string{"curl"}, json.RawMessage(`{"command":"curl x"}`)) {
			t.Errorf("default classifier called %s a read", name)
		}
	}
	if c.Seed("job-x") != "job-x" {
		t.Error("default classifier stripped a prefix")
	}
	if c.JobRecord != DefaultJobRecord {
		t.Errorf("job record = %+v", c.JobRecord)
	}
}

func TestWriteToolsWinOverReadTools(t *testing.T) {
	c, err := New(&config.EntityUse{ReadTools: []string{"MCP__*QUIPU*"}, WriteTools: []string{"*import*"}})
	if err != nil {
		t.Fatal(err)
	}
	if !c.IsRead("mcp__quipu__quipu_search", nil, nil) || c.IsRead("mcp__quipu__quipu_import", nil, nil) {
		t.Error("read/write globs misapplied")
	}
}

func TestNewRejectsBadPatterns(t *testing.T) {
	if _, err := New(&config.EntityUse{ItemPattern: "("}); err == nil {
		t.Error("bad item_pattern accepted")
	}
	if _, err := New(&config.EntityUse{ReadTools: []string{"["}}); err == nil {
		t.Error("bad read_tools glob accepted")
	}
}

func TestShellWritesAreNotReads(t *testing.T) {
	c, err := New(&config.EntityUse{
		ReadPrograms:  []string{"tool", "mem", "curl"},
		WriteCommands: []string{"tool create", "tool update", "tool comment", "tool close", "mem record"},
		ReadPaths:     []string{"/search", "/query", "/api/*/ask"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		cmd  string
		want bool
	}{
		{`tool show proj-1`, true},
		{`tool --json show proj-1 | head`, true},
		{`tool create --title x`, false},
		{`tool --json update proj-1 --status done`, false},
		{`tool comment proj-1 "done"`, false},
		{`tool close proj-1`, false},
		{`tool show proj-1 && tool close proj-1`, false},
		{`mem recall decision`, true},
		{`mem record decision x`, false},
		{`curl -s "$Q/search?q=x"`, true},
		{`curl https://q.test/entity/x`, true},
		{`curl -s "$Q/search" -d '{"query":"x"}'`, true},
		{`curl -XPOST https://q.test/api/v1/ask -d '{}'`, true},
		{`curl -G https://q.test/import -d q=x`, true},
		{`curl -X POST "$Q/import" -d @f.ttl`, false},
		{`curl --request=POST https://q.test/import`, false},
		{`curl "$Q/episode" --data-binary @f`, false},
		{`curl "$Q/episode" --json '{}'`, false},
		{`curl -F file=@x https://q.test/upload`, false},
		{`curl -X PUT "$Q/search"`, false},
		{`curl -X PATCH "$Q/entity/x"`, false},
		{`curl -X DELETE "$Q/entity/x"`, false},
		{`curl -d x`, false},
		{`curl -s "$Q/search" -d '{}' && curl -X POST "$Q/import" -d '{}'`, false},
		{`git status`, false},
		{`tool show 'unterminated`, false},
	}
	for _, tc := range cases {
		in, _ := json.Marshal(map[string]string{"command": tc.cmd})
		argv0 := []string{"tool", "mem", "curl"}
		if got := c.IsRead("Bash", argv0, in); got != tc.want {
			t.Errorf("IsRead(%q) = %v, want %v", tc.cmd, got, tc.want)
		}
	}
	// A shell read with no command to check is not a read.
	if c.IsRead("Bash", []string{"tool"}, nil) {
		t.Error("shell call without a command called a read")
	}
	// Codex's exec_command input names the command "cmd".
	if !c.IsRead("exec_command", []string{"tool"}, json.RawMessage(`{"cmd":"tool show proj-1"}`)) {
		t.Error("cmd field not read")
	}
}
