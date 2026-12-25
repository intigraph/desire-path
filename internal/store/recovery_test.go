package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
)

func TestArgumentDiff(t *testing.T) {
	cases := []struct {
		name, failed, recovered string
		changed                 []string
		valuesOnly              bool
	}{
		{"value changed", `{"file_path":"/a","limit":5}`, `{"limit":5,"file_path":"/b"}`, []string{"file_path"}, true},
		{"large IDs", `{"id":9007199254740992}`, `{"id":9007199254740993}`, []string{"id"}, true},
		{"nested decimals", `{"a":[{"x":1.00,"y":-0},9007199254740993]}`, `{"a":[{"y":0.0,"x":10e-1},9.007199254740993e+15]}`, []string{}, false},
		{"numeric string", `{"a":"1e0"}`, `{"a":1}`, []string{"a"}, true},
		{"semantically equal", `{"a":{"x":1,"y":2}}`, `{ "a": {"y":2,"x":1} }`, []string{}, false},
		{"key added", `{"a":1}`, `{"a":1,"b":2}`, []string{"b"}, false},
		{"key renamed", `{"path":"/a"}`, `{"file_path":"/a"}`, []string{"file_path", "path"}, false},
		{"value and key changed", `{"a":1,"b":2}`, `{"a":3}`, []string{"a", "b"}, false},
		{"failed not object", `"ls"`, `{"a":1}`, nil, false},
		{"recovered missing", `{"a":1}`, ``, nil, false},
		{"null input", `null`, `{"a":1}`, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changed, valuesOnly := ArgumentDiff(json.RawMessage(tc.failed), json.RawMessage(tc.recovered))
			if !reflect.DeepEqual(changed, tc.changed) || valuesOnly != tc.valuesOnly {
				t.Fatalf("got (%#v, %v), want (%#v, %v)", changed, valuesOnly, tc.changed, tc.valuesOnly)
			}
		})
	}
}

func recordFailure(t *testing.T, s *SQLiteStore, id, tool, input, category string, ts time.Time) {
	t.Helper()
	if err := s.RecordDesire(context.Background(), model.Desire{
		ID: id, ToolName: tool, ToolInput: json.RawMessage(input), Error: "boom", Category: category, Timestamp: ts,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryKeepsCorrectedArgumentsAndCategorizesWrongArgument(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour)
	recordFailure(t, s, "d1", "Read", `{"file_path":"/wrong","limit":10}`, "", base)

	input := json.RawMessage(`{"file_path":"/right","limit":10}`)
	if err := s.DetectAndRecordRecovery(ctx, model.Invocation{
		ID: "inv1", ToolName: "Read", Timestamp: base.Add(time.Minute), ToolInput: input,
	}); err != nil {
		t.Fatal(err)
	}
	recs, err := s.ListRecoveries(ctx, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("recoveries = %d, want 1", len(recs))
	}
	r := recs[0]
	if r.DesireID != "d1" || string(r.ToolInput) != string(input) {
		t.Fatalf("recovery lost the corrected input: %#v", r)
	}
	if !reflect.DeepEqual(r.ChangedKeys, []string{"file_path"}) || r.Category != model.CategoryWrongArgument {
		t.Fatalf("recovery diff = %v %q, want [file_path] wrong-argument", r.ChangedKeys, r.Category)
	}
	ds, err := s.ListDesires(ctx, ListOpts{Category: model.CategoryWrongArgument})
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 1 || ds[0].ID != "d1" {
		t.Fatalf("failed desire not categorized wrong-argument: %#v", ds)
	}
}

func TestRecoveryNotWrongArgumentWhenKeysDiffer(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour)
	recordFailure(t, s, "d1", "Grep", `{"regex":"x"}`, "", base)
	if err := s.DetectAndRecordRecovery(ctx, model.Invocation{
		ID: "inv1", ToolName: "Grep", Timestamp: base.Add(time.Minute), ToolInput: json.RawMessage(`{"pattern":"x"}`),
	}); err != nil {
		t.Fatal(err)
	}
	recs, _ := s.ListRecoveries(ctx, time.Time{}, 0)
	if len(recs) != 1 || recs[0].Category != "" || !reflect.DeepEqual(recs[0].ChangedKeys, []string{"pattern", "regex"}) {
		t.Fatalf("unexpected recovery: %#v", recs)
	}
	ds, _ := s.ListDesires(ctx, ListOpts{})
	if len(ds) != 1 || ds[0].Category != "" {
		t.Fatalf("desire must stay uncategorized: %#v", ds)
	}
}

func TestRecoveryKeepsExistingDesireCategory(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour)
	recordFailure(t, s, "d1", "Bash", `{"command":"foo"}`, model.CategoryEnvNeed, base)
	if err := s.DetectAndRecordRecovery(ctx, model.Invocation{
		ID: "inv1", ToolName: "Bash", Timestamp: base.Add(time.Minute), ToolInput: json.RawMessage(`{"command":"bar"}`),
	}); err != nil {
		t.Fatal(err)
	}
	recs, _ := s.ListRecoveries(ctx, time.Time{}, 0)
	if len(recs) != 1 || recs[0].Category != model.CategoryWrongArgument {
		t.Fatalf("unexpected recovery: %#v", recs)
	}
	ds, _ := s.ListDesires(ctx, ListOpts{})
	if len(ds) != 1 || ds[0].Category != model.CategoryEnvNeed {
		t.Fatalf("existing category overwritten: %#v", ds)
	}
}

func TestRecoveryWithoutInputStillRecorded(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour)
	recordFailure(t, s, "d1", "Write", `{"file_path":"/a"}`, "", base)
	if err := s.DetectAndRecordRecovery(ctx, model.Invocation{ID: "inv1", ToolName: "Write", Timestamp: base.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	recs, _ := s.ListRecoveries(ctx, time.Time{}, 0)
	if len(recs) != 1 || recs[0].ToolInput != nil || recs[0].ChangedKeys != nil || recs[0].Category != "" {
		t.Fatalf("unexpected recovery: %#v", recs)
	}
}

func TestRecoveryScope(t *testing.T) {
	now := time.Date(2025, 1, 1, 12, 0, 0, 1, time.UTC)
	for _, tc := range []struct {
		name, source, session, invSource, invSession string
		age                                          time.Duration
		want                                         int
	}{
		{"other session", "test", "a", "test", "b", time.Second, 0},
		{"other source", "test", "a", "other", "a", time.Second, 0},
		{"unknown source", "", "a", "test", "a", time.Second, 0},
		{"unknown session", "test", "a", "test", "", time.Second, 0},
		{"both sessions missing", "test", "", "test", "", time.Second, 1},
		{"both sources missing", "", "a", "", "a", time.Second, 1},
		{"same time", "", "", "", "", 0, 0},
		{"future", "", "", "", "", -time.Nanosecond, 0},
		{"whole second", "", "", "", "", time.Nanosecond, 1},
		{"expired", "", "", "", "", 7 * 24 * time.Hour, 0},
		{"inside window", "", "", "", "", 7*24*time.Hour - time.Nanosecond, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			ctx := t.Context()
			if err := s.RecordDesire(ctx, model.Desire{ID: "failure", ToolName: "Read", Source: tc.source, SessionID: tc.session, Timestamp: now.Add(-tc.age), Error: "missing", ToolInput: json.RawMessage(`{"id":1}`)}); err != nil {
				t.Fatal(err)
			}
			if err := s.DetectAndRecordRecovery(ctx, model.Invocation{ID: "success", ToolName: "Read", Source: tc.invSource, InstanceID: tc.invSession, Timestamp: now, ToolInput: json.RawMessage(`{"id":2}`)}); err != nil {
				t.Fatal(err)
			}
			recs, err := s.ListRecoveries(ctx, time.Time{}, 0)
			if err != nil || len(recs) != tc.want {
				t.Fatalf("recoveries = %v, %v", recs, err)
			}
			ds, err := s.ListDesires(ctx, ListOpts{Category: model.CategoryWrongArgument})
			if err != nil || len(ds) != tc.want {
				t.Fatalf("categorized = %v, %v", ds, err)
			}
		})
	}
}

func TestRecoveryInterleavedReplay(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	base := time.Now().UTC()
	for i, session := range []string{"a", "b", "a"} {
		id := []string{"first", "second", "future"}[i]
		if err := s.RecordDesire(ctx, model.Desire{ID: id, ToolName: "Read", SessionID: session, Source: "test", Timestamp: base.Add(time.Duration(i) * time.Minute), Error: "missing", ToolInput: json.RawMessage(`{"id":9007199254740992}`)}); err != nil {
			t.Fatal(err)
		}
	}
	for i, session := range []string{"a", "b", "a"} {
		if err := s.DetectAndRecordRecovery(ctx, model.Invocation{ID: []string{"one", "two", "repeat"}[i], ToolName: "Read", InstanceID: session, Source: "test", Timestamp: base.Add(time.Duration(90+i) * time.Second), ToolInput: json.RawMessage(`{"id":9007199254740993}`)}); err != nil {
			t.Fatal(err)
		}
	}
	recs, err := s.ListRecoveries(ctx, time.Time{}, 0)
	if err != nil || len(recs) != 2 || recs[0].DesireID != "second" || recs[1].DesireID != "first" || recs[1].Category != model.CategoryWrongArgument {
		t.Fatalf("recoveries = %v, %v", recs, err)
	}
}

func TestMigrateV8RollbackAndRetry(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.db.Exec(`DROP TABLE recoveries; UPDATE schema_version SET version = 5`); err != nil {
		t.Fatal(err)
	}
	if err := s.migrateOne(6); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE schema_version SET version = 7;
 CREATE TRIGGER interrupt BEFORE UPDATE ON schema_version BEGIN SELECT RAISE(ABORT,'interrupted'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(); err == nil {
		t.Fatal("expected version update to fail")
	}
	var version, columns int
	if err := s.db.QueryRow(`SELECT version,(SELECT count(*) FROM pragma_table_info('recoveries')) FROM schema_version`).Scan(&version, &columns); err != nil {
		t.Fatal(err)
	}
	if version != 7 || columns != 4 {
		t.Fatalf("after rollback version %d columns %d", version, columns)
	}
	if _, err := s.db.Exec("DROP TRIGGER interrupt"); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&version); err != nil || version != 8 {
		t.Fatalf("retry version %d, %v", version, err)
	}
}

// The lookup must read only its own session's window: not every failure ever
// stored, and not those of other sessions.
func TestPrecedingFailureLookupUsesTheSessionIndex(t *testing.T) {
	s := newTestStore(t)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+precedingFailureSQL, "", "", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if len(plan) == 0 || !strings.Contains(plan[0], "idx_desires_session_time (<expr>=? AND timestamp>?)") {
		t.Errorf("plan %q does not start from the session index", plan)
	}
}

// An existing store gets the index on open and keeps its schema version, so an
// older release can still open it.
func TestSessionIndexIsAddedWithoutANewSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desires.db")
	for _, drop := range []bool{true, false} {
		s, err := New(path)
		if err != nil {
			t.Fatal(err)
		}
		var version, indexes int
		if err := s.db.QueryRow(`SELECT version, (SELECT count(*) FROM sqlite_master WHERE name = 'idx_desires_session_time') FROM schema_version`).Scan(&version, &indexes); err != nil {
			t.Fatal(err)
		}
		if version != 8 || indexes != 1 {
			t.Errorf("version %d, indexes %d; want 8 and 1", version, indexes)
		}
		if drop {
			if _, err := s.db.Exec("DROP INDEX idx_desires_session_time"); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecoveryWindowEdgesAreExact(t *testing.T) {
	ctx := context.Background()
	for _, fraction := range []time.Duration{0, 500 * time.Millisecond} {
		now := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC).Add(fraction)
		for name, tc := range map[string]struct {
			age  time.Duration
			want int
		}{
			"just inside":     {7*24*time.Hour - time.Nanosecond, 1},
			"exactly on edge": {7 * 24 * time.Hour, 0},
			"just outside":    {7*24*time.Hour + time.Nanosecond, 0},
		} {
			s := newTestStore(t)
			if err := s.RecordDesire(ctx, model.Desire{ID: "d", ToolName: "Bash", Error: "no", Source: "x", SessionID: "s", Timestamp: now.Add(-tc.age)}); err != nil {
				t.Fatal(err)
			}
			if err := s.DetectAndRecordRecovery(ctx, model.Invocation{ID: "i", ToolName: "Bash", Source: "x", InstanceID: "s", Timestamp: now}); err != nil {
				t.Fatal(err)
			}
			got, err := s.ListRecoveries(ctx, time.Time{}, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.want {
				t.Errorf("%s (+%v): %d recoveries, want %d", name, fraction, len(got), tc.want)
			}
		}
	}
}
