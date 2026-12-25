package ingest

import (
	"context"
	"strings"
	"testing"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/redact"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
)

// All mail text and credentials below are synthetic.

// pemBlock builds a synthetic private key block. The markers are assembled
// so that no literal key header appears in source.
func pemBlock(body string) string {
	dash := strings.Repeat("-", 5)
	kind := "PRIVATE" + " KEY"
	return dash + "BEGIN " + kind + dash + `\n` + body + `\n` + dash + "END " + kind + dash
}

func TestMailToolCallStoresNoText(t *testing.T) {
	s := newTestStore(t)
	raw := `{"tool_name":"mcp__claude_ai_Gmail__get_thread","session_id":"s1",` +
		`"tool_input":{"thread_id":"t-synthetic-1"},` +
		`"tool_response":{"content":[{"type":"text","text":"Subject: synthetic private letter"}]},` +
		`"hook_event_name":"PostToolUse"}`
	inv, err := Ingest(context.Background(), s, []byte(raw), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if inv.ToolName != "mcp__claude_ai_Gmail__get_thread" || inv.InstanceID != "s1" {
		t.Fatalf("row lost its identity: %+v", inv)
	}
	meta := metadataOf(t, s, "mcp__claude_ai_Gmail__get_thread")
	for _, key := range []string{"tool_response", "tool_input"} {
		if _, ok := meta[key]; ok {
			t.Errorf("%s stored for a no-store tool", key)
		}
	}
	if string(meta["tool_response_bytes"]) == "" || string(meta["tool_response_bytes"]) == "0" {
		t.Errorf("response size not kept: %s", meta["tool_response_bytes"])
	}
	if string(meta["tool_input_bytes"]) == "" {
		t.Error("input size not kept")
	}
	if got := string(meta["no_store"]); got != `"mcp__*mail*"` {
		t.Errorf("no_store = %s", got)
	}
	invs, _ := s.ListInvocations(context.Background(), store.InvocationOpts{})
	for _, row := range invs {
		if strings.Contains(string(row.Metadata), "synthetic private") || strings.Contains(string(row.Metadata), "t-synthetic-1") {
			t.Fatalf("private text reached the store: %s", row.Metadata)
		}
	}
}

func TestFailedNoStoreCallKeepsNoInputOnDesire(t *testing.T) {
	s := newTestStore(t)
	raw := `{"tool_name":"mcp__claude_ai_Google_Calendar__get_event","session_id":"s1",` +
		`"tool_input":{"event_id":"synthetic-dentist"},"error":"event synthetic-dentist not found"}`
	inv, err := Ingest(context.Background(), s, []byte(raw), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if !inv.IsError {
		t.Fatal("failure lost")
	}
	desires, err := s.ListDesires(context.Background(), store.ListOpts{})
	if err != nil || len(desires) != 1 {
		t.Fatalf("desires = %d, %v", len(desires), err)
	}
	d := desires[0]
	if strings.Contains(string(d.ToolInput), "dentist") || strings.Contains(d.Error, "dentist") || strings.Contains(string(d.Metadata), "dentist") {
		t.Fatalf("private text kept on desire: input=%s error=%q meta=%s", d.ToolInput, d.Error, d.Metadata)
	}
}

func TestNoStoreIsConfigurable(t *testing.T) {
	t.Cleanup(func() { SetNoStore(redact.DefaultNoStoreRule()) })
	SetNoStore(redact.NewNoStore(false, []string{"mcp__acme__*"}))
	s := newTestStore(t)
	for _, raw := range []string{
		`{"tool_name":"mcp__claude_ai_Gmail__get_thread","session_id":"s1","tool_response":"synthetic mail kept"}`,
		`{"tool_name":"mcp__acme__fetch","session_id":"s1","tool_response":"synthetic acme withheld"}`,
	} {
		if _, err := Ingest(context.Background(), s, []byte(raw), "claude-code"); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := metadataOf(t, s, "mcp__claude_ai_Gmail__get_thread")["tool_response"]; !ok {
		t.Error("defaults disabled, but mail response withheld")
	}
	if _, ok := metadataOf(t, s, "mcp__acme__fetch")["tool_response"]; ok {
		t.Error("configured pattern did not withhold")
	}
}

func TestRedactionCoversStoredResponseAndInput(t *testing.T) {
	useTestReads(t)
	s := newTestStore(t)
	// A Quipu read keeps its input (readEvidence) and its response.
	raw := `{"tool_name":"mcp__quipu__quipu_query","session_id":"s1",` +
		`"tool_input":{"query":"SELECT 1","note":"password=fakeInputPw1"},` +
		`"tool_response":"row 1\nAuthorization: Bearer fakeRespToken0123456789\n` + pemBlock("MIIfake") + `"}`
	if _, err := Ingest(context.Background(), s, []byte(raw), "claude-code"); err != nil {
		t.Fatal(err)
	}
	meta := metadataOf(t, s, "mcp__quipu__quipu_query")
	all := ""
	for _, v := range meta {
		all += string(v)
	}
	for _, secret := range []string{"fakeInputPw1", "fakeRespToken0123456789", "MIIfake"} {
		if strings.Contains(all, secret) {
			t.Errorf("credential %q stored", secret)
		}
	}
	if !strings.Contains(string(meta["tool_response"]), "row 1") || !strings.Contains(string(meta["tool_input"]), "SELECT 1") {
		t.Errorf("ordinary text lost: %s / %s", meta["tool_response"], meta["tool_input"])
	}
	if string(meta["redacted_credentials"]) == "" {
		t.Error("redaction count not recorded")
	}
}

func TestRedactionCoversFailedInputOnDesire(t *testing.T) {
	s := newTestStore(t)
	raw := `{"tool_name":"Bash","session_id":"s1",` +
		`"tool_input":{"command":"curl -H 'Authorization: Bearer fakeCmdToken0123456789' https://example.test"},` +
		`"error":"401 for token=fakeErrToken99"}`
	if _, err := Ingest(context.Background(), s, []byte(raw), "claude-code"); err != nil {
		t.Fatal(err)
	}
	desires, err := s.ListDesires(context.Background(), store.ListOpts{})
	if err != nil || len(desires) != 1 {
		t.Fatalf("desires = %d, %v", len(desires), err)
	}
	d := desires[0]
	blob := string(d.ToolInput) + d.Error + string(d.Metadata)
	for _, secret := range []string{"fakeCmdToken0123456789", "fakeErrToken99"} {
		if strings.Contains(blob, secret) {
			t.Errorf("credential %q kept on desire", secret)
		}
	}
	if !strings.Contains(string(d.ToolInput), "https://example.test") {
		t.Errorf("command lost: %s", d.ToolInput)
	}
}

func TestFailedInputKeyParamsRedactedOnDesire(t *testing.T) {
	s := newTestStore(t)
	raw := `{"tool_name":"Bash","session_id":"s1",` +
		`"tool_input":{"command":"curl 'https://example.test/search?q=a&key=fakeQueryKey42'","sshKey":"fakeMemberKey77"},` +
		`"error":"exit 1"}`
	if _, err := Ingest(context.Background(), s, []byte(raw), "claude-code"); err != nil {
		t.Fatal(err)
	}
	desires, err := s.ListDesires(context.Background(), store.ListOpts{})
	if err != nil || len(desires) != 1 {
		t.Fatalf("desires = %d, %v", len(desires), err)
	}
	d := desires[0]
	blob := string(d.ToolInput) + d.Error + string(d.Metadata)
	for _, secret := range []string{"fakeQueryKey42", "fakeMemberKey77"} {
		if strings.Contains(blob, secret) {
			t.Errorf("credential %q kept on desire: %s", secret, blob)
		}
	}
	if !strings.Contains(string(d.ToolInput), "q=a") {
		t.Errorf("command lost: %s", d.ToolInput)
	}
}

func TestPrepareDesireUsesInputRules(t *testing.T) {
	d := model.Desire{ToolName: "Bash", Source: "claude-code",
		ToolInput: []byte(`{"command":"x --url 'https://h/?key=fakePrepKey1'","apiKey":"fakePrepKey2"}`)}
	PrepareDesire(&d)
	for _, secret := range []string{"fakePrepKey1", "fakePrepKey2"} {
		if strings.Contains(string(d.ToolInput), secret) {
			t.Errorf("credential %q kept: %s", secret, d.ToolInput)
		}
	}
}

// The credential redaction pass runs inside IngestFields, before the row is
// written: a hook's time limit around IngestFields therefore covers it.
func TestRedactionRunsInsideIngestFieldsBeforeTheWrite(t *testing.T) {
	s := newTestStore(t)
	var rowsAtRedaction = -1
	restore := setRedactionStall(func() {
		rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
		if err == nil {
			rowsAtRedaction = len(rows)
		}
	})
	defer restore()
	if _, err := IngestFields(context.Background(), s, &source.Fields{ToolName: "Bash", InstanceID: "s1", Error: "Authorization: Bearer abc.def"}, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if rowsAtRedaction != 0 {
		t.Fatalf("redaction pass saw %d stored rows, want it to run before the write", rowsAtRedaction)
	}
}
