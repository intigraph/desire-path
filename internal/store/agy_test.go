package store

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/scbrown/desire-path/internal/model"
)

func TestAgyCompanionProof(t *testing.T) {
	for _, tt := range []struct{ name, change string }{
		{"missing invocation", "DELETE FROM invocations WHERE id='linked'"},
		{"missing desire", "DELETE FROM desires WHERE id='linked-desire'"},
		{"altered link", "UPDATE invocations SET metadata='{}' WHERE id='linked'"},
		{"extra invocation", "INSERT INTO invocations(id,source,tool_name,timestamp,metadata) SELECT 'extra','other',tool_name,timestamp,metadata FROM invocations WHERE id='linked'"},
		{"extra desire", "INSERT INTO desires(id,source,tool_name,timestamp,error,metadata) SELECT 'extra','other',tool_name,timestamp,error,metadata FROM desires WHERE id='linked-desire'"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "fixture.db")
			db, err := New(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx := t.Context()
			c := AgyCompletion{Version: "v1", Source: "agy", Session: "s", Call: "c", Outcome: "success", Invocation: "original", Desire: "original-desire", Companion: "linked", CompanionDesire: "linked-desire", CompanionLink: "parent", PolicyFingerprint: sha256.Sum256([]byte("fixture"))}
			key := make([]byte, 32)
			raw := []byte("fixture")
			err = c.CompleteAgy(ctx, path, key, raw, func(s Store) error {
				if err := s.RecordInvocation(ctx, model.Invocation{ID: c.Invocation, Source: c.Source, InstanceID: c.Session, ToolName: "tool", Metadata: json.RawMessage(`{"tool_use_id":"c"}`)}); err != nil {
					return err
				}
				link := json.RawMessage(`{"parent":"original"}`)
				if err := s.RecordInvocation(ctx, model.Invocation{ID: c.Companion, Source: "fixture", ToolName: "linked", Metadata: link, IsError: true, Error: "failed"}); err != nil {
					return err
				}
				return s.RecordDesire(ctx, model.Desire{ID: c.CompanionDesire, Source: "fixture", ToolName: "linked", Metadata: link, Error: "failed"})
			})
			if err != nil {
				t.Fatal(err)
			}
			retry := func() error {
				return c.CompleteAgy(ctx, path, key, raw, func(Store) error { t.Fatal("retry attempted ingestion"); return nil })
			}
			if err := retry(); err != nil {
				t.Fatal(err)
			}
			if _, err := db.db.Exec(tt.change); err != nil {
				t.Fatal(err)
			}
			if err := retry(); !errors.Is(err, errEvidence) {
				t.Fatalf("expected refusal, got %v", err)
			}
		})
	}
}
