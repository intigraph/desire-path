package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
)

// fakeSource implements source.Source for testing.
type fakeSource struct {
	name   string
	fields *source.Fields
	err    error
}

func (f *fakeSource) Name() string        { return f.name }
func (f *fakeSource) Description() string { return "fake source for testing" }
func (f *fakeSource) Extract([]byte) (*source.Fields, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.fields, nil
}

// fakeStore records calls to RecordInvocation and RecordDesire for test inspection.
type fakeStore struct {
	recorded  []model.Invocation
	desires   []model.Desire
	err       error
	desireErr error
}

func (f *fakeStore) RecordInvocation(_ context.Context, inv model.Invocation) error {
	if f.err != nil {
		return f.err
	}
	f.recorded = append(f.recorded, inv)
	return nil
}

func (f *fakeStore) RecordDesire(_ context.Context, d model.Desire) error {
	if f.desireErr != nil {
		return f.desireErr
	}
	f.desires = append(f.desires, d)
	return nil
}
func (f *fakeStore) ListDesires(context.Context, store.ListOpts) ([]model.Desire, error) {
	return nil, nil
}
func (f *fakeStore) GetPaths(context.Context, store.PathOpts) ([]model.Path, error) {
	return nil, nil
}
func (f *fakeStore) SetAlias(context.Context, model.Alias) error { return nil }
func (f *fakeStore) GetAlias(context.Context, string, string, string, string, string) (*model.Alias, error) {
	return nil, nil
}
func (f *fakeStore) GetAliases(context.Context) ([]model.Alias, error) { return nil, nil }
func (f *fakeStore) DeleteAlias(context.Context, string, string, string, string, string) (bool, error) {
	return false, nil
}
func (f *fakeStore) GetRulesForTool(context.Context, string) ([]model.Alias, error) { return nil, nil }
func (f *fakeStore) Stats(context.Context) (store.Stats, error)                     { return store.Stats{}, nil }
func (f *fakeStore) InspectPath(context.Context, store.InspectOpts) (*store.InspectResult, error) {
	return &store.InspectResult{}, nil
}
func (f *fakeStore) ListInvocations(context.Context, store.InvocationOpts) ([]model.Invocation, error) {
	return nil, nil
}
func (f *fakeStore) InvocationStats(context.Context) (store.InvocationStatsResult, error) {
	return store.InvocationStatsResult{}, nil
}
func (f *fakeStore) ListTurns(context.Context, store.TurnOpts) ([]store.TurnRow, error) {
	return nil, nil
}
func (f *fakeStore) TurnPatternStats(context.Context, store.TurnOpts) ([]store.TurnPattern, error) {
	return nil, nil
}
func (f *fakeStore) ToolTurnStats(context.Context, store.TurnOpts) ([]store.ToolTurnStat, error) {
	return nil, nil
}
func (f *fakeStore) DetectAndRecordRecovery(context.Context, model.Invocation) error {
	return nil
}
func (f *fakeStore) ListRecoveries(context.Context, time.Time, int) ([]model.Recovery, error) {
	return nil, nil
}
func (f *fakeStore) RecoveryStats(context.Context) ([]model.RecoveryStat, error) {
	return nil, nil
}
func (f *fakeStore) SetDocMapping(context.Context, model.DocMapping) error      { return nil }
func (f *fakeStore) GetDocMappings(context.Context) ([]model.DocMapping, error) { return nil, nil }
func (f *fakeStore) DeleteDocMapping(context.Context, string) (bool, error)     { return false, nil }
func (f *fakeStore) SuggestDocs(context.Context, string, string) ([]model.DocMapping, error) {
	return nil, nil
}
func (f *fakeStore) IncrementDocMatchCount(context.Context, string) error { return nil }
func (f *fakeStore) StrugglingTools(context.Context, store.StrugglingOpts) ([]model.StrugglingTool, error) {
	return nil, nil
}
func (f *fakeStore) Close() error { return nil }

// registerTestSource registers a fake source and returns a cleanup function
// that removes it from the registry. Since the source registry uses a global
// map with no unregister, we use a unique name per test to avoid conflicts.
func registerTestSource(t *testing.T, name string, fields *source.Fields, err error) {
	t.Helper()
	src := &fakeSource{name: name, fields: fields, err: err}
	source.Register(src)
}

func TestIngestFullClaudeCodePayload(t *testing.T) {
	srcName := "test-claude-code-full"
	registerTestSource(t, srcName, &source.Fields{
		ToolName:   "Bash",
		InstanceID: "session-abc123",
		CWD:        "/home/user/project",
		Error:      "command not found",
		Extra: map[string]json.RawMessage{
			"hook_event_name": json.RawMessage(`"PostToolUseFailure"`),
			"tool_use_id":     json.RawMessage(`"toolu_01xyz"`),
			"transcript_path": json.RawMessage(`"/tmp/transcript"`),
			"permission_mode": json.RawMessage(`"default"`),
		},
	}, nil)

	fs := &fakeStore{}
	before := time.Now()
	inv, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	after := time.Now()

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fs.recorded) != 1 {
		t.Fatalf("expected 1 recorded invocation, got %d", len(fs.recorded))
	}

	// Verify all Invocation fields.
	if inv.ToolName != "Bash" {
		t.Errorf("ToolName = %q, want %q", inv.ToolName, "Bash")
	}
	if inv.Source != srcName {
		t.Errorf("Source = %q, want %q", inv.Source, srcName)
	}
	if inv.InstanceID != "session-abc123" {
		t.Errorf("InstanceID = %q, want %q", inv.InstanceID, "session-abc123")
	}
	if inv.CWD != "/home/user/project" {
		t.Errorf("CWD = %q, want %q", inv.CWD, "/home/user/project")
	}
	if inv.Error != "command not found" {
		t.Errorf("Error = %q, want %q", inv.Error, "command not found")
	}
	if !inv.IsError {
		t.Error("IsError should be true when Error is non-empty")
	}

	// UUID should be auto-generated.
	if inv.ID == "" {
		t.Error("ID should be auto-generated")
	}
	if len(inv.ID) != 36 {
		t.Errorf("ID %q does not look like a UUID", inv.ID)
	}

	// Timestamp should be auto-generated between before and after.
	if inv.Timestamp.Before(before) || inv.Timestamp.After(after) {
		t.Errorf("Timestamp %v not between %v and %v", inv.Timestamp, before, after)
	}
}

func TestIngestExtraFieldsInMetadata(t *testing.T) {
	srcName := "test-extra-metadata"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Read",
		Extra: map[string]json.RawMessage{
			"hook_event_name": json.RawMessage(`"PostToolUseFailure"`),
			"tool_use_id":     json.RawMessage(`"toolu_99abc"`),
			"custom_field":    json.RawMessage(`42`),
		},
	}, nil)

	fs := &fakeStore{}
	inv, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if inv.Metadata == nil {
		t.Fatal("Metadata should not be nil when Extra fields exist")
	}

	var meta map[string]json.RawMessage
	if err := json.Unmarshal(inv.Metadata, &meta); err != nil {
		t.Fatalf("unmarshaling metadata: %v", err)
	}

	// Verify each Extra field is in Metadata.
	var hookEvent string
	if err := json.Unmarshal(meta["hook_event_name"], &hookEvent); err != nil {
		t.Fatalf("unmarshaling hook_event_name: %v", err)
	}
	if hookEvent != "PostToolUseFailure" {
		t.Errorf("metadata.hook_event_name = %q, want %q", hookEvent, "PostToolUseFailure")
	}

	var toolUseID string
	if err := json.Unmarshal(meta["tool_use_id"], &toolUseID); err != nil {
		t.Fatalf("unmarshaling tool_use_id: %v", err)
	}
	if toolUseID != "toolu_99abc" {
		t.Errorf("metadata.tool_use_id = %q, want %q", toolUseID, "toolu_99abc")
	}

	var customField int
	if err := json.Unmarshal(meta["custom_field"], &customField); err != nil {
		t.Fatalf("unmarshaling custom_field: %v", err)
	}
	if customField != 42 {
		t.Errorf("metadata.custom_field = %d, want %d", customField, 42)
	}
}

func TestIngestNoExtraFieldsNoMetadata(t *testing.T) {
	srcName := "test-no-extra"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Write",
	}, nil)

	fs := &fakeStore{}
	inv, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if inv.Metadata != nil {
		t.Errorf("Metadata should be nil when no Extra fields, got %s", string(inv.Metadata))
	}
}

func TestIngestMissingToolNameReturnsError(t *testing.T) {
	srcName := "test-no-toolname"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "",
		CWD:      "/tmp",
	}, nil)

	fs := &fakeStore{}
	_, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err == nil {
		t.Fatal("expected error for missing tool_name, got nil")
	}
	if !strings.Contains(err.Error(), "tool_name") {
		t.Errorf("error %q should mention tool_name", err.Error())
	}

	// Store should not have been called.
	if len(fs.recorded) != 0 {
		t.Errorf("expected 0 recorded invocations, got %d", len(fs.recorded))
	}
}

func TestIngestUnknownSourceReturnsError(t *testing.T) {
	fs := &fakeStore{}
	_, err := Ingest(context.Background(), fs, []byte(`{}`), "nonexistent-source")
	if err == nil {
		t.Fatal("expected error for unknown source, got nil")
	}
	if !strings.Contains(err.Error(), "unknown source") {
		t.Errorf("error %q should contain 'unknown source'", err.Error())
	}
	if !strings.Contains(err.Error(), "nonexistent-source") {
		t.Errorf("error %q should contain source name", err.Error())
	}

	// Store should not have been called.
	if len(fs.recorded) != 0 {
		t.Errorf("expected 0 recorded invocations, got %d", len(fs.recorded))
	}
}

func TestIngestUUIDAutoGenerated(t *testing.T) {
	srcName := "test-uuid-autogen"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Glob",
	}, nil)

	fs := &fakeStore{}
	inv1, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// ID should be a valid UUID (36 chars with hyphens).
	if inv1.ID == "" {
		t.Error("ID should be auto-generated, got empty string")
	}
	if len(inv1.ID) != 36 {
		t.Errorf("ID %q does not look like a UUID (expected 36 chars)", inv1.ID)
	}

	// Two ingestions should produce different UUIDs.
	srcName2 := "test-uuid-autogen-2"
	registerTestSource(t, srcName2, &source.Fields{
		ToolName: "Glob",
	}, nil)
	inv2, err := Ingest(context.Background(), fs, []byte(`{}`), srcName2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if inv1.ID == inv2.ID {
		t.Errorf("two ingestions should produce different UUIDs, both got %q", inv1.ID)
	}
}

func TestIngestTimestampAutoGenerated(t *testing.T) {
	srcName := "test-timestamp-autogen"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Edit",
	}, nil)

	fs := &fakeStore{}
	before := time.Now()
	inv, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	after := time.Now()

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if inv.Timestamp.IsZero() {
		t.Error("Timestamp should be auto-generated, got zero value")
	}
	if inv.Timestamp.Before(before) || inv.Timestamp.After(after) {
		t.Errorf("Timestamp %v not between %v and %v", inv.Timestamp, before, after)
	}
}

func TestIngestIsErrorSetFromError(t *testing.T) {
	tests := []struct {
		name    string
		srcName string
		error   string
		want    bool
	}{
		{
			name:    "error present sets IsError true",
			srcName: "test-iserror-true",
			error:   "something failed",
			want:    true,
		},
		{
			name:    "no error sets IsError false",
			srcName: "test-iserror-false",
			error:   "",
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registerTestSource(t, tt.srcName, &source.Fields{
				ToolName: "Bash",
				Error:    tt.error,
			}, nil)

			fs := &fakeStore{}
			inv, err := Ingest(context.Background(), fs, []byte(`{}`), tt.srcName)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if inv.IsError != tt.want {
				t.Errorf("IsError = %v, want %v", inv.IsError, tt.want)
			}
		})
	}
}

func TestIngestStoreError(t *testing.T) {
	srcName := "test-store-error"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Bash",
	}, nil)

	fs := &fakeStore{err: fmt.Errorf("db connection failed")}
	_, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "storing invocation") {
		t.Errorf("error %q should contain 'storing invocation'", err.Error())
	}
}

func TestIngestExtractError(t *testing.T) {
	srcName := "test-extract-error"
	registerTestSource(t, srcName, nil, fmt.Errorf("malformed payload"))

	fs := &fakeStore{}
	_, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "extracting fields") {
		t.Errorf("error %q should contain 'extracting fields'", err.Error())
	}

	if len(fs.recorded) != 0 {
		t.Errorf("expected 0 recorded invocations, got %d", len(fs.recorded))
	}
}

func TestIngestReturnedValueMatchesStored(t *testing.T) {
	srcName := "test-return-matches"
	registerTestSource(t, srcName, &source.Fields{
		ToolName:   "Grep",
		InstanceID: "inst-42",
		CWD:        "/var/log",
	}, nil)

	fs := &fakeStore{}
	inv, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fs.recorded) != 1 {
		t.Fatalf("expected 1 recorded, got %d", len(fs.recorded))
	}

	stored := fs.recorded[0]
	if inv.ID != stored.ID {
		t.Errorf("returned ID %q != stored ID %q", inv.ID, stored.ID)
	}
	if inv.ToolName != stored.ToolName {
		t.Errorf("returned ToolName %q != stored ToolName %q", inv.ToolName, stored.ToolName)
	}
	if !inv.Timestamp.Equal(stored.Timestamp) {
		t.Errorf("returned Timestamp %v != stored Timestamp %v", inv.Timestamp, stored.Timestamp)
	}
}

func TestIngestDualWriteOnError(t *testing.T) {
	srcName := "test-dualwrite-error"
	registerTestSource(t, srcName, &source.Fields{
		ToolName:   "Bash",
		InstanceID: "sess-abc",
		ToolInput:  json.RawMessage(`{"command":"rm -rf /"}`),
		CWD:        "/home/user",
		Error:      "permission denied",
		Extra: map[string]json.RawMessage{
			"hook_event_name": json.RawMessage(`"PostToolUseFailure"`),
		},
	}, nil)

	fs := &fakeStore{}
	inv, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Invocation should be recorded.
	if len(fs.recorded) != 1 {
		t.Fatalf("expected 1 invocation, got %d", len(fs.recorded))
	}

	// Desire should also be recorded (dual-write).
	if len(fs.desires) != 1 {
		t.Fatalf("expected 1 desire, got %d", len(fs.desires))
	}

	d := fs.desires[0]

	// Desire should have its own UUID, distinct from the invocation.
	if d.ID == "" {
		t.Error("desire ID should be auto-generated")
	}
	if d.ID == inv.ID {
		t.Error("desire ID should differ from invocation ID")
	}

	// Fields should map correctly.
	if d.ToolName != "Bash" {
		t.Errorf("desire ToolName = %q, want %q", d.ToolName, "Bash")
	}
	if d.Error != "permission denied" {
		t.Errorf("desire Error = %q, want %q", d.Error, "permission denied")
	}
	if d.Source != srcName {
		t.Errorf("desire Source = %q, want %q", d.Source, srcName)
	}
	if d.SessionID != "sess-abc" {
		t.Errorf("desire SessionID = %q, want %q", d.SessionID, "sess-abc")
	}
	if d.CWD != "/home/user" {
		t.Errorf("desire CWD = %q, want %q", d.CWD, "/home/user")
	}
	if string(d.ToolInput) != `{"command":"rm -rf /"}` {
		t.Errorf("desire ToolInput = %s, want %s", d.ToolInput, `{"command":"rm -rf /"}`)
	}

	// Timestamp should match the invocation.
	if !d.Timestamp.Equal(inv.Timestamp) {
		t.Errorf("desire Timestamp %v != invocation Timestamp %v", d.Timestamp, inv.Timestamp)
	}

	// Metadata should be populated from Extra.
	if d.Metadata == nil {
		t.Fatal("desire Metadata should not be nil when Extra fields exist")
	}
}

func TestIngestNoDualWriteOnSuccess(t *testing.T) {
	srcName := "test-dualwrite-success"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Read",
		CWD:      "/tmp",
	}, nil)

	fs := &fakeStore{}
	_, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Invocation should be recorded.
	if len(fs.recorded) != 1 {
		t.Fatalf("expected 1 invocation, got %d", len(fs.recorded))
	}

	// Desire should NOT be recorded for successful invocations.
	if len(fs.desires) != 0 {
		t.Errorf("expected 0 desires for success, got %d", len(fs.desires))
	}
}

func TestIngestCategorizesEnvNeed(t *testing.T) {
	srcName := "test-categorize-envneed"
	registerTestSource(t, srcName, &source.Fields{
		ToolName:  "Bash",
		ToolInput: json.RawMessage(`{"command":"cargo-insta test"}`),
		Error:     "bash: cargo-insta: command not found",
	}, nil)

	fs := &fakeStore{}
	_, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fs.desires) != 1 {
		t.Fatalf("expected 1 desire, got %d", len(fs.desires))
	}

	d := fs.desires[0]
	if d.Category != "env-need" {
		t.Errorf("desire Category = %q, want %q", d.Category, "env-need")
	}
}

func TestIngestNoCategoryForGenericBashError(t *testing.T) {
	srcName := "test-no-category-generic"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Bash",
		Error:    "permission denied",
	}, nil)

	fs := &fakeStore{}
	_, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fs.desires) != 1 {
		t.Fatalf("expected 1 desire, got %d", len(fs.desires))
	}

	d := fs.desires[0]
	if d.Category != "" {
		t.Errorf("desire Category = %q, want empty", d.Category)
	}
}

func TestEnrichTurnContextFromTranscript(t *testing.T) {
	// Create a minimal transcript file.
	dir := t.TempDir()
	transcriptPath := dir + "/session.jsonl"
	transcript := `{"type":"user","uuid":"u1","parentUuid":null,"sessionId":"sess-enrich","timestamp":"2026-01-15T10:00:00Z","message":{"role":"user","content":"Fix the bug"}}
{"type":"assistant","uuid":"a1","parentUuid":"u1","sessionId":"sess-enrich","timestamp":"2026-01-15T10:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_001","name":"Grep","input":{"pattern":"bug"}}]}}
{"type":"user","uuid":"r1","parentUuid":"a1","sessionId":"sess-enrich","timestamp":"2026-01-15T10:00:02Z","sourceToolAssistantUUID":"a1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_001","content":"found"}]}}
{"type":"assistant","uuid":"a2","parentUuid":"r1","sessionId":"sess-enrich","timestamp":"2026-01-15T10:00:03Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_002","name":"Read","input":{"file_path":"bug.go"}}]}}
{"type":"user","uuid":"r2","parentUuid":"a2","sessionId":"sess-enrich","timestamp":"2026-01-15T10:00:04Z","sourceToolAssistantUUID":"a2","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_002","content":"file content"}]}}
{"type":"assistant","uuid":"a3","parentUuid":"r2","sessionId":"sess-enrich","timestamp":"2026-01-15T10:00:05Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_003","name":"Edit","input":{"old":"x","new":"y"}}]}}
{"type":"system","uuid":"s1","parentUuid":"a3","sessionId":"sess-enrich","timestamp":"2026-01-15T10:00:06Z","subtype":"stop_hook_summary","hookCount":0,"hookErrors":[],"preventedContinuation":false}
{"type":"system","uuid":"s2","parentUuid":"s1","sessionId":"sess-enrich","timestamp":"2026-01-15T10:00:06Z","subtype":"turn_duration","durationMs":6000}
`
	if err := os.WriteFile(transcriptPath, []byte(transcript), 0644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}

	// Test enrichment for the second tool call (toolu_002 = Read at sequence 1).
	fields := &source.Fields{
		ToolName:   "Read",
		InstanceID: "sess-enrich",
		Extra: map[string]json.RawMessage{
			"transcript_path": json.RawMessage(fmt.Sprintf("%q", transcriptPath)),
			"tool_use_id":     json.RawMessage(`"toolu_002"`),
		},
	}

	inv := model.Invocation{
		ID:         "enrich-1",
		Source:     "claude-code",
		InstanceID: "sess-enrich",
		ToolName:   "Read",
		Timestamp:  time.Now().UTC(),
	}

	enrichTurnContext(nil, &inv, fields)

	if inv.TurnID != "sess-enrich:0" {
		t.Errorf("TurnID = %q, want %q", inv.TurnID, "sess-enrich:0")
	}
	if inv.TurnSequence != 1 {
		t.Errorf("TurnSequence = %d, want 1", inv.TurnSequence)
	}
	if inv.TurnLength != 3 {
		t.Errorf("TurnLength = %d, want 3", inv.TurnLength)
	}
}

func TestEnrichTurnContextNoTranscript(t *testing.T) {
	fields := &source.Fields{
		ToolName: "Read",
	}
	inv := model.Invocation{
		ID:       "no-transcript",
		ToolName: "Read",
	}

	enrichTurnContext(nil, &inv, fields)

	if inv.TurnID != "" {
		t.Errorf("TurnID should be empty without transcript, got %q", inv.TurnID)
	}
}

func TestEnrichTurnContextMissingFile(t *testing.T) {
	fields := &source.Fields{
		ToolName: "Read",
		Extra: map[string]json.RawMessage{
			"transcript_path": json.RawMessage(`"/nonexistent/path.jsonl"`),
			"tool_use_id":     json.RawMessage(`"toolu_999"`),
		},
	}
	inv := model.Invocation{
		ID:       "missing-file",
		ToolName: "Read",
	}

	enrichTurnContext(nil, &inv, fields)

	// Should gracefully skip.
	if inv.TurnID != "" {
		t.Errorf("TurnID should be empty for missing file, got %q", inv.TurnID)
	}
}

func TestEnrichTurnContextToolUseIDNotFound(t *testing.T) {
	dir := t.TempDir()
	transcriptPath := dir + "/session.jsonl"
	transcript := `{"type":"user","uuid":"u1","parentUuid":null,"sessionId":"sess-nf","timestamp":"2026-01-15T10:00:00Z","message":{"role":"user","content":"Hi"}}
{"type":"assistant","uuid":"a1","parentUuid":"u1","sessionId":"sess-nf","timestamp":"2026-01-15T10:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_001","name":"Read","input":{}}]}}
`
	if err := os.WriteFile(transcriptPath, []byte(transcript), 0644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}

	fields := &source.Fields{
		ToolName: "Read",
		Extra: map[string]json.RawMessage{
			"transcript_path": json.RawMessage(fmt.Sprintf("%q", transcriptPath)),
			"tool_use_id":     json.RawMessage(`"toolu_999"`), // doesn't exist
		},
	}
	inv := model.Invocation{
		ID:       "not-found",
		ToolName: "Read",
	}

	enrichTurnContext(nil, &inv, fields)

	if inv.TurnID != "" {
		t.Errorf("TurnID should be empty when tool_use_id not found, got %q", inv.TurnID)
	}
}

func TestIngestDualWriteDesireStoreError(t *testing.T) {
	srcName := "test-dualwrite-desire-err"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Bash",
		Error:    "tool failed",
	}, nil)

	fs := &fakeStore{desireErr: fmt.Errorf("desire table full")}
	_, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err == nil {
		t.Fatal("expected error when RecordDesire fails, got nil")
	}
	if !strings.Contains(err.Error(), "storing desire") {
		t.Errorf("error %q should contain 'storing desire'", err.Error())
	}
}

// writeTranscript writes a JSONL transcript file and returns the path.
func writeTranscript(t *testing.T, lines string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatalf("writing transcript: %v", err)
	}
	return path
}

func TestEnrichTurnContextNoTranscriptPath(t *testing.T) {
	srcName := "test-enrich-no-path"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Read",
		Extra: map[string]json.RawMessage{
			"tool_use_id": json.RawMessage(`"toolu_001"`),
		},
	}, nil)

	fs := &fakeStore{}
	inv, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Without transcript_path, turn fields should be zero.
	if inv.TurnID != "" {
		t.Errorf("TurnID: got %q, want empty", inv.TurnID)
	}
	if inv.TurnSequence != 0 {
		t.Errorf("TurnSequence: got %d, want 0", inv.TurnSequence)
	}
	if inv.TurnLength != 0 {
		t.Errorf("TurnLength: got %d, want 0", inv.TurnLength)
	}
}

func TestEnrichTurnContextNoToolUseID(t *testing.T) {
	transcriptPath := writeTranscript(t, `{"type":"user","uuid":"u1","sessionId":"s","timestamp":"2026-01-15T10:00:00Z","message":{"role":"user","content":"hi"}}`)

	srcName := "test-enrich-no-tooluseid"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Read",
		Extra: map[string]json.RawMessage{
			"transcript_path": json.RawMessage(fmt.Sprintf(`%q`, transcriptPath)),
		},
	}, nil)

	fs := &fakeStore{}
	inv, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if inv.TurnID != "" {
		t.Errorf("TurnID should be empty without tool_use_id, got %q", inv.TurnID)
	}
}

func TestEnrichTurnContextMissingTranscriptFile(t *testing.T) {
	srcName := "test-enrich-missing-file"
	registerTestSource(t, srcName, &source.Fields{
		ToolName: "Read",
		Extra: map[string]json.RawMessage{
			"tool_use_id":     json.RawMessage(`"toolu_001"`),
			"transcript_path": json.RawMessage(`"/nonexistent/transcript.jsonl"`),
		},
	}, nil)

	fs := &fakeStore{}
	inv, err := Ingest(context.Background(), fs, []byte(`{}`), srcName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Gracefully falls back to zero values.
	if inv.TurnID != "" {
		t.Errorf("TurnID should be empty for missing file, got %q", inv.TurnID)
	}
}

func TestExtraString(t *testing.T) {
	tests := []struct {
		name  string
		extra map[string]json.RawMessage
		key   string
		want  string
	}{
		{"present", map[string]json.RawMessage{"k": json.RawMessage(`"val"`)}, "k", "val"},
		{"missing key", map[string]json.RawMessage{}, "k", ""},
		{"nil map", nil, "k", ""},
		{"non-string value", map[string]json.RawMessage{"k": json.RawMessage(`42`)}, "k", ""},
		{"empty string", map[string]json.RawMessage{"k": json.RawMessage(`""`)}, "k", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extraString(tt.extra, tt.key)
			if got != tt.want {
				t.Errorf("extraString(%v, %q) = %q, want %q", tt.extra, tt.key, got, tt.want)
			}
		})
	}
}

func TestQuipuReviewAlongsideUnchangedOrdinaryRecord(t *testing.T) {
	t.Setenv("DP_QUIPU_REVIEW", "1")
	t.Setenv("DP_AGENT", "reviewer")
	f := &source.Fields{ToolName: "mcp__homelab__quipu_query", InstanceID: "secret-session-marker", CWD: "secret-workdir-marker", ToolInput: json.RawMessage(`{"query":"SELECT ?secretVar WHERE { <https://secret.example/> ?p \"secret-literal-marker\" }"}`), Extra: map[string]json.RawMessage{
		"tool_response":   json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"parse error at secret-literal-marker"}]}`),
		"transcript_path": json.RawMessage(`"secret-transcript-marker"`),
	}}
	s := &fakeStore{}
	inv, err := IngestFields(context.Background(), s, f, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if inv.IsError || inv.ToolName != f.ToolName || inv.InstanceID != f.InstanceID || inv.CWD != f.CWD || len(s.recorded) != 2 || len(s.desires) != 1 {
		t.Fatalf("ordinary behavior changed or companion missing: writes=%d/%d", len(s.recorded), len(s.desires))
	}
	// Legacy storage stays byte-for-byte the same as capture disabled, apart
	// from generated identity/time. Privacy assertions apply to review rows.
	t.Setenv("DP_QUIPU_REVIEW", "")
	ordinary, err := IngestFields(context.Background(), &fakeStore{}, f, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	ordinary.ID, ordinary.Timestamp = inv.ID, inv.Timestamp
	before, _ := json.Marshal(ordinary)
	after, _ := json.Marshal(inv)
	if string(before) != string(after) {
		t.Fatal("capture rewrote the ordinary invocation")
	}
	if s.recorded[1].ToolName != "quipu-review:quipu_query" {
		t.Fatal("review must use a separate tool namespace for legacy recovery")
	}
	if s.recorded[1].Source != "quipu-review" || !s.recorded[1].IsError {
		t.Fatal("review identity/failure missing")
	}
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(s.recorded[1].Metadata, &metadata); err != nil {
		t.Fatal(err)
	}
	var parent string
	if err := json.Unmarshal(metadata["review_of"], &parent); err != nil || parent != inv.ID {
		t.Fatal("review lost its ordinary invocation link")
	}
	encoded, err := json.Marshal([]any{s.recorded[1], s.desires})
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"secret-session-marker", "secret-workdir-marker", "secretVar", "secret.example", "secret-literal-marker", "secret-transcript-marker"} {
		if strings.Contains(string(encoded), marker) {
			t.Fatalf("persisted %q", marker)
		}
	}
	if !strings.Contains(string(encoded), "quipu_review") || !strings.Contains(string(encoded), "reviewer") {
		t.Fatal("safe metadata absent")
	}
}

func TestQuipuReviewRemainsOptIn(t *testing.T) {
	t.Setenv("DP_QUIPU_REVIEW", "")
	f := &source.Fields{ToolName: "mcp__homelab__quipu_query", InstanceID: "session-control", Extra: map[string]json.RawMessage{"tool_response": json.RawMessage(`{"isError":true}`)}}
	inv, err := IngestFields(context.Background(), &fakeStore{}, f, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if inv.IsError || inv.InstanceID != "session-control" {
		t.Fatal("disabled path changed existing behavior")
	}
}

func TestClaudeSubagentTurnMarker(t *testing.T) {
	for _, tc := range []struct{ name, extra, want string }{
		{"child", `,"agent_id":"worker-1"`, "subagent"},
		{"main", "", ""},
		{"empty", `,"agent_id":""`, ""},
		{"blank", `,"agent_id":" "`, ""},
		{"invalid", `,"agent_id":17`, ""},
		{"nested", `,"tool_input":{"agent_id":"child"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &fakeStore{}
			raw := []byte(`{"hook_event_name":"PostToolUse","session_id":"sess","tool_name":"Read","tool_use_id":"call"` + tc.extra + "}")
			if _, err := Ingest(t.Context(), s, raw, "claude-code"); err != nil {
				t.Fatal(err)
			}
			got := s.recorded[0]
			if got.TurnID != tc.want || got.TurnLength != 0 || got.TurnSequence != 0 {
				t.Fatalf("stored turn %q length %d sequence %d, want %q with zero length and sequence", got.TurnID, got.TurnLength, got.TurnSequence, tc.want)
			}
		})
	}
}
