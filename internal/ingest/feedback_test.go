package ingest

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
)

func TestFeedbackCategoriesPersistAndFilter(t *testing.T) {
	s, err := store.New(filepath.Join(t.TempDir(), "desires.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	cases := []struct{ category, reason string }{
		{model.CategoryMissingCommand, "command unavailable"},
		{model.CategoryRejectedCall, "scope denied: read-only"},
		{model.CategoryAccessRequest, ""},
		{model.CategoryEnvNeed, "missing installed tool"},
		{model.CategoryTurnPattern, ""},
	}
	for _, tc := range cases {
		raw, _ := json.Marshal(map[string]string{"tool_name": "example", "category": tc.category, "error": tc.reason})
		inv, err := Ingest(ctx, s, raw, "feedback")
		if err != nil {
			t.Fatal(err)
		}
		if inv.IsError != (tc.reason != "") {
			t.Fatalf("feedback must not manufacture a failure: %#v", inv)
		}
		got, err := s.ListDesires(ctx, store.ListOpts{Category: tc.category})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Category != tc.category || got[0].Error != tc.reason {
			t.Fatalf("%s: %#v", tc.category, got)
		}
	}
}

func TestInvalidFeedbackWritesNothing(t *testing.T) {
	for _, tc := range []struct{ category, reason string }{
		{"unknown", "reason"}, {"rejected-call", ""}, {"rejected-call", " \n\t"},
	} {
		s := &fakeStore{}
		_, err := IngestFields(context.Background(), s, &source.Fields{ToolName: "example", Category: tc.category, Error: tc.reason}, "feedback")
		if err == nil || len(s.recorded) != 0 || len(s.desires) != 0 {
			t.Fatalf("invalid feedback written: %q %v %#v", tc.category, err, s)
		}
	}
}

func TestFeedbackDoesNotReclassifyExistingEnvironmentNeed(t *testing.T) {
	s := &fakeStore{}
	_, err := IngestFields(context.Background(), s, &source.Fields{ToolName: "Bash", Error: "bash: missing-tool: command not found"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.desires) != 1 || s.desires[0].Category != model.CategoryEnvNeed {
		t.Fatalf("%#v", s.desires)
	}
}
