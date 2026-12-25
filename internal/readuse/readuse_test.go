package readuse

import (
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
		if c.IsRead(name, []string{"curl"}) {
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
	if !c.IsRead("mcp__quipu__quipu_search", nil) || c.IsRead("mcp__quipu__quipu_import", nil) {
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
