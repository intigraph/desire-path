package store

import (
	"context"
	"encoding/json"
	"reflect"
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
