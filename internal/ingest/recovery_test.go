package ingest

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
)

func TestIngestRecoveryKeepsCorrectedInput(t *testing.T) {
	s, err := store.New(filepath.Join(t.TempDir(), "desires.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	failed := json.RawMessage(`{"file_path":"/repo/READMe.md"}`)
	fixed := json.RawMessage(`{"file_path":"/repo/README.md"}`)
	if _, err := IngestFields(ctx, s, &source.Fields{ToolName: "Read", ToolInput: failed, Error: "File does not exist."}, "test"); err != nil {
		t.Fatal(err)
	}
	// Recovery lookup compares stored timestamp strings; keep the success clearly later.
	time.Sleep(1100 * time.Millisecond)
	if _, err := IngestFields(ctx, s, &source.Fields{ToolName: "Read", ToolInput: fixed}, "test"); err != nil {
		t.Fatal(err)
	}
	recs, err := s.ListRecoveries(ctx, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || string(recs[0].ToolInput) != string(fixed) || recs[0].Category != model.CategoryWrongArgument {
		t.Fatalf("recovery = %#v", recs)
	}
}
