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
	add("sd", "Bash", false, `{"command_argv0":["git","readprog"]}`)
	add("git", "Bash", false, `{"command_argv0":["git"]}`)
	add("failed", "mcp__quipu__quipu_query", true, `{}`)
	add("other", "Read", false, `{"tool_response":"r"}`)
	add("bad-meta", "Bash", false, `not json`)

	got := map[string]bool{}
	if err := s.ScanReads(ctx, time.Time{}, testGlobs, testPrograms, func(r ReadRow) error { got[r.ID] = true; return nil }); err != nil {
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

var (
	testGlobs    = []string{"mcp__*quipu*"}
	testPrograms = []string{"readprog"}
)

func TestScanReadsWithNothingConfiguredReturnsNothing(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	inv := model.Invocation{ID: "q", Source: "claude-code", ToolName: "mcp__quipu__quipu_ask", Timestamp: time.Now(), Metadata: []byte(`{}`)}
	if err := s.RecordInvocation(ctx, inv); err != nil {
		t.Fatal(err)
	}
	n := 0
	if err := s.ScanReads(ctx, time.Time{}, nil, nil, func(ReadRow) error { n++; return nil }); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("ScanReads with no globs or programs returned %d rows", n)
	}
}

// A fractional second sorts before "Z" as a string; --until must compare
// times, so 12.5Z is not before 12Z.
func TestScanReadsUntilComparesTimesNotStrings(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	until := time.Date(2026, 12, 25, 0, 0, 12, 0, time.UTC)
	for id, at := range map[string]time.Time{
		"before": until.Add(-500 * time.Millisecond),
		"after":  until.Add(500 * time.Millisecond),
		"at":     until,
	} {
		inv := model.Invocation{ID: id, Source: "claude-code", ToolName: "mcp__quipu__quipu_ask", Timestamp: at, Metadata: []byte(`{}`)}
		if err := s.RecordInvocation(ctx, inv); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	if err := s.ScanReads(ctx, until, testGlobs, nil, func(r ReadRow) error { got = append(got, r.ID); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "before" {
		t.Errorf("ScanReads until = %v, want [before]", got)
	}
}

func TestScanReadsUntil(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	for i, id := range []string{"early", "late"} {
		inv := model.Invocation{ID: id, Source: "claude-code", ToolName: "mcp__quipu__quipu_ask", Timestamp: base.Add(time.Duration(i) * time.Hour), Metadata: []byte(`{}`)}
		if err := s.RecordInvocation(ctx, inv); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	if err := s.ScanReads(ctx, base.Add(30*time.Minute), testGlobs, testPrograms, func(r ReadRow) error { got = append(got, r.ID); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "early" {
		t.Errorf("ScanReads until = %v", got)
	}
}
