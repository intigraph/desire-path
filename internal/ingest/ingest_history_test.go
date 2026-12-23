package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
)

// historyReads fails the test when ingest asks for a history-wide read.
type historyReads struct {
	store.Store
	t *testing.T
}

func (h historyReads) TurnPatternStats(ctx context.Context, o store.TurnOpts) ([]store.TurnPattern, error) {
	h.t.Error("ingest read every recorded turn (TurnPatternStats)")
	return h.Store.TurnPatternStats(ctx, o)
}

func (h historyReads) ListDesires(ctx context.Context, o store.ListOpts) ([]model.Desire, error) {
	h.t.Error("ingest listed recorded desires (ListDesires)")
	return h.Store.ListDesires(ctx, o)
}

// storeWithHistory returns a store holding rows invocations in turns of ten.
func storeWithHistory(t *testing.T, rows int) *store.SQLiteStore {
	t.Helper()
	path := filepath.Join(t.TempDir(), "desires.db")
	s, err := store.New(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i + 1 < ?)
		INSERT INTO invocations (id, source, instance_id, tool_name, timestamp, metadata,
			turn_id, turn_sequence, turn_length)
		SELECT 'h' || i, 'claude-code', 's' || (i / 100), 'Tool' || (i % 7), ?, ?,
			's' || (i / 100) || ':' || (i / 10), i % 10, 10 FROM n`,
		rows, time.Now().UTC().Format(time.RFC3339Nano), strings.Repeat("x", 500)); err != nil {
		t.Fatal(err)
	}
	return s
}

// A call in a long turn costs the same however much history is stored.
func TestIngestCostDoesNotGrowWithHistory(t *testing.T) {
	var lines strings.Builder
	lines.WriteString(`{"type":"user","uuid":"u","sessionId":"live","timestamp":"2026-01-15T10:00:00Z","message":{"role":"user","content":"go"}}` + "\n")
	for i := range 6 {
		fmt.Fprintf(&lines, `{"type":"assistant","uuid":"a%d","sessionId":"live","timestamp":"2026-01-15T10:00:0%dZ","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_%d","name":"Read","input":{}}]}}`+"\n", i, i+1, i)
	}
	fields := &source.Fields{ToolName: "Read", InstanceID: "live", Extra: map[string]json.RawMessage{
		"transcript_path": json.RawMessage(fmt.Sprintf("%q", writeTranscript(t, lines.String()))),
		"tool_use_id":     json.RawMessage(`"toolu_5"`),
	}}

	// The median of several calls, so one slow disk sync does not decide it.
	cost := func(rows int) time.Duration {
		s := historyReads{storeWithHistory(t, rows), t}
		var took []time.Duration
		for range 9 {
			start := time.Now()
			inv, err := IngestFields(context.Background(), s, fields, "claude-code")
			took = append(took, time.Since(start))
			if err != nil {
				t.Fatal(err)
			}
			if inv.TurnID != "live:0" || inv.TurnSequence != 5 || inv.TurnLength != 6 {
				t.Fatalf("turn fields: got %q %d %d", inv.TurnID, inv.TurnSequence, inv.TurnLength)
			}
		}
		slices.Sort(took)
		return took[len(took)/2]
	}
	small, large := cost(100), cost(50_000)
	t.Logf("median ingest: %v with 100 stored calls, %v with 50000", small, large)
	if limit := 5*small + 50*time.Millisecond; large > limit {
		t.Errorf("ingest took %v with 50000 stored calls and %v with 100", large, small)
	}
}
