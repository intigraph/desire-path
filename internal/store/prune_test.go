package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
)

func pruneMeta(t *testing.T, s *SQLiteStore, table, id string) map[string]json.RawMessage {
	t.Helper()
	var meta string
	if err := s.db.QueryRow(`SELECT metadata FROM `+table+` WHERE id = ?`, id).Scan(&meta); err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(meta), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPruneResponses(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-30 * 24 * time.Hour)
	body := `{"tool_response":"PRIVATE MAIL BODY","stdout":"out","tool_input":{"q":"x"},"turn":3}`
	for _, inv := range []model.Invocation{
		{ID: "old", Source: "claude-code", ToolName: "mcp__x", Timestamp: cutoff.Add(-time.Hour), Metadata: json.RawMessage(body)},
		// Within the cutoff's second but after it: not pruned.
		{ID: "edge", Source: "claude-code", ToolName: "mcp__x", Timestamp: cutoff.Add(500 * time.Millisecond), Metadata: json.RawMessage(body)},
		{ID: "new", Source: "claude-code", ToolName: "mcp__x", Timestamp: now, Metadata: json.RawMessage(body)},
		{ID: "bare", Source: "claude-code", ToolName: "mcp__x", Timestamp: cutoff.Add(-time.Hour), Metadata: json.RawMessage(`{"turn":1}`)},
	} {
		if err := s.RecordInvocation(ctx, inv); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordDesire(ctx, model.Desire{ID: "d-old", ToolName: "mcp__x", Error: "boom", Timestamp: cutoff.Add(-time.Hour), Metadata: json.RawMessage(body)}); err != nil {
		t.Fatal(err)
	}

	dry, err := s.PruneResponses(ctx, PruneOptions{Before: cutoff, Now: now, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if dry.Invocations != 1 || dry.Desires != 1 {
		t.Fatalf("dry run = %+v, want 1 invocation and 1 desire", dry)
	}
	if _, ok := pruneMeta(t, s, "invocations", "old")["tool_response"]; !ok {
		t.Fatal("dry run wrote")
	}

	res, err := s.PruneResponses(ctx, PruneOptions{Before: cutoff, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if res != dry {
		t.Errorf("prune %+v differs from dry run %+v", res, dry)
	}
	if res.MetadataBytesBefore != 2*int64(len(body)) || res.ResponseBytes != 2*int64(len(`"PRIVATE MAIL BODY"`)+len(`"out"`)) {
		t.Errorf("bytes = %+v", res)
	}
	for _, c := range []struct{ table, id string }{{"invocations", "old"}, {"desires", "d-old"}} {
		m := pruneMeta(t, s, c.table, c.id)
		for _, k := range []string{"tool_response", "stdout"} {
			if _, ok := m[k]; ok {
				t.Errorf("%s %s keeps %s", c.table, c.id, k)
			}
		}
		if string(m["tool_response_bytes"]) != "19" || string(m["stdout_bytes"]) != "5" {
			t.Errorf("%s %s sizes = %s %s", c.table, c.id, m["tool_response_bytes"], m["stdout_bytes"])
		}
		if string(m["tool_input"]) != `{"q":"x"}` || string(m["turn"]) != "3" {
			t.Errorf("%s %s lost other metadata: %v", c.table, c.id, m)
		}
		if string(m["response_pruned"]) != `"2026-12-25T12:00:00Z"` {
			t.Errorf("response_pruned = %s", m["response_pruned"])
		}
	}
	for _, id := range []string{"edge", "new"} {
		if _, ok := pruneMeta(t, s, "invocations", id)["tool_response"]; !ok {
			t.Errorf("%s lost its response", id)
		}
	}
	var rows int
	if err := s.db.QueryRow(`SELECT count(*) FROM invocations`).Scan(&rows); err != nil || rows != 4 {
		t.Errorf("rows = %d, %v; prune must keep every row", rows, err)
	}

	again, err := s.PruneResponses(ctx, PruneOptions{Before: cutoff, Now: now})
	if err != nil || again.Invocations != 0 || again.Desires != 0 {
		t.Errorf("second prune = %+v, %v; want nothing", again, err)
	}
}

func TestPruneResponsesRowIDBound(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	old := time.Now().Add(-90 * 24 * time.Hour)
	for _, id := range []string{"a", "b"} {
		if err := s.RecordInvocation(ctx, model.Invocation{ID: id, Source: "x", ToolName: "t", Timestamp: old, Metadata: json.RawMessage(`{"tool_response":"r"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	var first int64
	if err := s.db.QueryRow(`SELECT rowid FROM invocations WHERE id = 'a'`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	res, err := s.PruneResponses(ctx, PruneOptions{Before: time.Now(), MaxInvocationRowID: first})
	if err != nil || res.Invocations != 1 {
		t.Fatalf("bounded prune = %+v, %v", res, err)
	}
	if _, ok := pruneMeta(t, s, "invocations", "b")["tool_response"]; !ok {
		t.Error("row past the bound was pruned")
	}
	res, err = s.PruneResponses(ctx, PruneOptions{Before: time.Now(), MaxInvocationRowID: -1})
	if err != nil || res.Invocations != 0 {
		t.Errorf("negative bound = %+v, %v; want no invocation", res, err)
	}
}

func TestPruneShrinksAfterVacuum(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	old := time.Now().Add(-90 * 24 * time.Hour)
	big, _ := json.Marshal(map[string]string{"tool_response": strings.Repeat("private ", 4096)})
	for i := range 50 {
		if err := s.RecordInvocation(ctx, model.Invocation{ID: string(rune('a'+i%26)) + strings.Repeat("x", i), Source: "x", ToolName: "t", Timestamp: old, Metadata: big}); err != nil {
			t.Fatal(err)
		}
	}
	before, err := s.Size(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PruneResponses(ctx, PruneOptions{Before: time.Now()}); err != nil {
		t.Fatal(err)
	}
	mid, _ := s.Size(ctx)
	if mid.FreeBytes == 0 {
		t.Errorf("prune freed no pages: %+v", mid)
	}
	if err := s.Vacuum(ctx); err != nil {
		t.Fatal(err)
	}
	after, _ := s.Size(ctx)
	if after.Bytes >= before.Bytes/4 {
		t.Errorf("size %d -> %d; vacuum should shrink the file", before.Bytes, after.Bytes)
	}
}

func TestPruneResponsesNeedsCutoff(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.PruneResponses(context.Background(), PruneOptions{}); err == nil {
		t.Error("prune with no cutoff accepted")
	}
}
