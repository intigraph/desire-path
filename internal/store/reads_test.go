package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
)

func TestScanReadsSelectsSuccessfulReadCandidatesAcrossPages(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	add := func(id, tool string, isErr bool, meta string) {
		t.Helper()
		inv := model.Invocation{ID: id, Source: "claude-code", InstanceID: "s", ToolName: tool, IsError: isErr, Timestamp: time.Now()}
		if meta != "" {
			inv.Metadata = []byte(meta)
		}
		if err := s.RecordInvocation(ctx, inv); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < readPage+3; i++ {
		add(fmt.Sprintf("q%d", i), "mcp__quipu__quipu_search", false, `{"tool_response":"r"}`)
	}
	add("sd", "Bash", false, `{"command_argv0":["git","sd"]}`)
	add("git", "Bash", false, `{"command_argv0":["git"]}`)
	add("failed", "mcp__quipu__quipu_query", true, `{}`)
	add("other", "Read", false, `{"tool_response":"r"}`)
	add("bad-meta", "Bash", false, `not json`)

	got := map[string]bool{}
	if err := s.ScanReads(ctx, func(r ReadRow) error { got[r.ID] = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != readPage+4 || !got["sd"] || !got["q0"] || !got[fmt.Sprintf("q%d", readPage+2)] {
		t.Errorf("ScanReads returned %d rows", len(got))
	}
	for _, id := range []string{"git", "failed", "other", "bad-meta"} {
		if got[id] {
			t.Errorf("ScanReads returned %s", id)
		}
	}
}
