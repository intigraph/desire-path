package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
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

// fillInvocations writes n invocations in one transaction; meta(i) gives the
// metadata and old(i) whether the row is before the cutoff.
func fillInvocations(t *testing.T, s *SQLiteStore, n int, cutoff time.Time, meta func(i int) string, old func(i int) bool) {
	t.Helper()
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		at := cutoff.Add(time.Hour)
		if old(i) {
			at = cutoff.Add(-time.Hour)
		}
		if _, err := tx.Exec(`INSERT INTO invocations (id, source, tool_name, timestamp, metadata) VALUES (?, 's', 't', ?, ?)`,
			fmt.Sprintf("i%05d", i), at.UTC().Format(time.RFC3339Nano), meta(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// countPageReads records each page read of the walk until the test ends.
func countPageReads(t *testing.T) *[][3]int64 {
	t.Helper()
	var reads [][3]int64
	prunePause = 0
	prunePageRead = func(table string, lo, hi int64) {
		if table == "invocations" {
			reads = append(reads, [3]int64{lo, hi, 0})
		}
	}
	t.Cleanup(func() { prunePause = 50 * time.Millisecond; prunePageRead = nil })
	return &reads
}

// A table where nothing matches is read in short rowid ranges up to its last
// rowid, never in one read through the whole table, in a dry run too.
func TestPruneNoMatchReadsShortPages(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	cutoff := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	const n = 2600
	fillInvocations(t, s, n, cutoff, func(int) string { return `{"turn":1}` }, func(int) bool { return true })
	reads := countPageReads(t)
	for _, dry := range []bool{true, false} {
		*reads = nil
		res, err := s.PruneResponses(ctx, PruneOptions{Before: cutoff, DryRun: dry})
		if err != nil || res.Invocations != 0 {
			t.Fatalf("dry=%v: %+v, %v; want nothing pruned", dry, res, err)
		}
		want := (n + prunePage - 1) / prunePage
		if len(*reads) != want {
			t.Fatalf("dry=%v: %d page reads, want %d", dry, len(*reads), want)
		}
		var next int64
		for _, r := range *reads {
			if r[0] != next || r[1]-r[0] > prunePage || r[1] <= r[0] {
				t.Fatalf("dry=%v: page (%d, %d], want a range from %d of at most %d rowids", dry, r[0], r[1], next, prunePage)
			}
			next = r[1]
		}
		if next != n {
			t.Fatalf("dry=%v: walk ended at rowid %d, want %d", dry, next, n)
		}
	}
}

// Across many pages, prune drops exactly the rows that match and the dry run
// counts the same rows.
func TestPruneDropsExactlyWhatMatched(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	cutoff := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	const n = 1700
	meta := func(i int) string {
		if i%3 == 0 {
			return `{"turn":1}`
		}
		return `{"tool_response":"secret","turn":1}`
	}
	old := func(i int) bool { return i%2 == 0 }
	match := func(i int) bool { return old(i) && i%3 != 0 }
	fillInvocations(t, s, n, cutoff, meta, old)
	want := 0
	for i := 0; i < n; i++ {
		if match(i) {
			want++
		}
	}
	countPageReads(t)
	dry, err := s.PruneResponses(ctx, PruneOptions{Before: cutoff, DryRun: true})
	if err != nil || dry.Invocations != want {
		t.Fatalf("dry run = %+v, %v; want %d", dry, err, want)
	}
	res, err := s.PruneResponses(ctx, PruneOptions{Before: cutoff})
	if err != nil || res.Invocations != want || res != dry {
		t.Fatalf("prune = %+v, %v; want %d and the dry run's %+v", res, err, want, dry)
	}
	for i := 0; i < n; i++ {
		m := pruneMeta(t, s, "invocations", fmt.Sprintf("i%05d", i))
		_, hasText := m["tool_response"]
		_, wasPruned := m["response_pruned"]
		keep := i%3 != 0 && !match(i)
		if hasText != keep || wasPruned != match(i) {
			t.Fatalf("row %d: match=%v, tool_response kept=%v (want %v), response_pruned=%v", i, match(i), hasText, keep, wasPruned)
		}
	}
	again, err := s.PruneResponses(ctx, PruneOptions{Before: cutoff})
	if err != nil || again.Invocations != 0 {
		t.Fatalf("second prune = %+v, %v; want nothing", again, err)
	}
}

func TestPruneResponsesRequiresPastCutoff(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name   string
		before time.Time
	}{
		{"equal", now},
		{"future", now.Add(time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			ctx := context.Background()
			inv := model.Invocation{ID: "old", Source: "x", ToolName: "t", Timestamp: now.Add(-time.Hour), Metadata: json.RawMessage(`{"tool_response":"secret"}`)}
			if err := s.RecordInvocation(ctx, inv); err != nil {
				t.Fatal(err)
			}
			if _, err := s.PruneResponses(ctx, PruneOptions{Before: tc.before, Now: now}); err == nil {
				t.Error("accepted a cutoff at or after now")
			}
			if got := pruneMeta(t, s, "invocations", inv.ID)["tool_response"]; string(got) != `"secret"` {
				t.Errorf("response after refused prune = %s, want original text", got)
			}
		})
	}
}

// VACUUM changes the schema version, and a rowid bound read under the old one
// is refused.
func TestPruneResponsesRefusesBoundFromBeforeVacuum(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.RecordInvocation(ctx, model.Invocation{ID: "old", Source: "x", ToolName: "t", Timestamp: time.Now().Add(-time.Hour), Metadata: json.RawMessage(`{"tool_response":"secret"}`)}); err != nil {
		t.Fatal(err)
	}
	v, err := s.SchemaVersion(ctx)
	if err != nil || v == 0 {
		t.Fatalf("schema version = %d, %v", v, err)
	}
	if err := s.Vacuum(ctx); err != nil {
		t.Fatal(err)
	}
	opts := PruneOptions{Before: time.Now(), MaxInvocationRowID: 1, SchemaVersion: v}
	if _, err := s.PruneResponses(ctx, opts); !errors.Is(err, ErrRowsRenumbered) {
		t.Fatalf("prune with a bound from before the vacuum: %v", err)
	}
	// The check under each page's lock catches a VACUUM during the prune.
	var res PruneResult
	if _, err := s.prunePage(ctx, "invocations", opts, 0, 1, &res); !errors.Is(err, ErrRowsRenumbered) {
		t.Fatalf("page with a bound from before the vacuum: %v", err)
	}
	if _, ok := pruneMeta(t, s, "invocations", "old")["tool_response"]; !ok {
		t.Fatal("refused prune dropped text")
	}
	if opts.SchemaVersion, err = s.SchemaVersion(ctx); err != nil {
		t.Fatal(err)
	}
	if res, err := s.PruneResponses(ctx, opts); err != nil || res.Invocations != 1 {
		t.Fatalf("prune with a current bound: %+v, %v", res, err)
	}
}

// A VACUUM by another connection between two pages stops the prune before it
// touches the next page.
func TestPruneStopsWhenVacuumedBetweenPages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dp.db")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	other, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	ctx := context.Background()
	const n = prunePage + 1 // the second row is alone on the second page
	for _, id := range []string{"first", "second"} {
		if err := s.RecordInvocation(ctx, model.Invocation{ID: id, Source: "x", ToolName: "t", Timestamp: time.Now().Add(-time.Hour), Metadata: json.RawMessage(`{"tool_response":"secret"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE invocations SET rowid = ? WHERE id = 'second'`, n); err != nil {
		t.Fatal(err)
	}
	v, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Run synchronously after the first commit, before the next page starts.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var pages int
	oldPause, oldRead := prunePause, prunePageRead
	t.Cleanup(func() { prunePause, prunePageRead = oldPause, oldRead })
	prunePause = 0
	prunePageRead = func(string, int64, int64) {
		pages++
		if pages == 1 {
			if err := other.Vacuum(ctx); err != nil {
				t.Fatalf("vacuum between pages: %v", err)
			}
		}
	}

	_, err = s.PruneResponses(ctx, PruneOptions{Before: time.Now(), MaxInvocationRowID: n, SchemaVersion: v})
	if !errors.Is(err, ErrRowsRenumbered) {
		t.Fatalf("prune with a vacuum between pages: %v", err)
	}
	if pages != 1 {
		t.Errorf("%d pages read, want 1", pages)
	}
	if _, ok := pruneMeta(t, s, "invocations", "second")["tool_response"]; !ok {
		t.Error("the page after the vacuum was pruned")
	}
}
