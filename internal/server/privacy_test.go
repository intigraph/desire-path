package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/store"
)

// All values below are synthetic.

func post(t *testing.T, url string, v any) {
	t.Helper()
	body, _ := json.Marshal(v)
	resp, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST %s: status %d", url, resp.StatusCode)
	}
}

func storedInvocation(t *testing.T, s store.Store, tool string) model.Invocation {
	t.Helper()
	invs, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
	if err != nil {
		t.Fatal(err)
	}
	for _, inv := range invs {
		if inv.ToolName == tool {
			return inv
		}
	}
	t.Fatalf("no stored invocation for %s", tool)
	return model.Invocation{}
}

func storedDesire(t *testing.T, s store.Store, tool string) model.Desire {
	t.Helper()
	ds, err := s.ListDesires(context.Background(), store.ListOpts{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if d.ToolName == tool {
			return d
		}
	}
	t.Fatalf("no stored desire for %s", tool)
	return model.Desire{}
}

func TestPostInvocationAppliesRedactionAndNoStore(t *testing.T) {
	srv, ts := testServer(t)
	now := time.Now().UTC().Truncate(time.Second)
	post(t, ts.URL+"/api/v1/invocations", model.Invocation{
		ID: "inv-cred", Source: "claude-code", ToolName: "Bash", IsError: true, Timestamp: now,
		Error:    "curl -u alice:fakePostPw1 failed",
		Metadata: json.RawMessage(`{"tool_response":"Authorization: Bearer fakePostToken0123456789","note":"row 1"}`),
	})
	post(t, ts.URL+"/api/v1/invocations", model.Invocation{
		ID: "inv-mail", Source: "claude-code", ToolName: "mcp__claude_ai_Gmail__get_thread", Timestamp: now,
		Metadata: json.RawMessage(`{"tool_response":"synthetic private mail body"}`),
	})

	cred := storedInvocation(t, srv.store, "Bash")
	all := cred.Error + string(cred.Metadata)
	for _, secret := range []string{"fakePostPw1", "fakePostToken0123456789"} {
		if strings.Contains(all, secret) {
			t.Errorf("credential %q stored: %s", secret, all)
		}
	}
	if !strings.Contains(string(cred.Metadata), "row 1") || !strings.Contains(string(cred.Metadata), "redacted_credentials") {
		t.Errorf("metadata = %s", cred.Metadata)
	}

	mail := storedInvocation(t, srv.store, "mcp__claude_ai_Gmail__get_thread")
	if strings.Contains(string(mail.Metadata), "private mail") {
		t.Errorf("no-store response stored: %s", mail.Metadata)
	}
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(mail.Metadata, &meta)
	if _, ok := meta["no_store"]; !ok {
		t.Errorf("no_store not recorded: %s", mail.Metadata)
	}
	if _, ok := meta["tool_response_bytes"]; !ok {
		t.Errorf("response size not kept: %s", mail.Metadata)
	}
}

func TestPostDesireAppliesRedactionAndNoStore(t *testing.T) {
	srv, ts := testServer(t)
	now := time.Now().UTC().Truncate(time.Second)
	post(t, ts.URL+"/api/v1/desires", model.Desire{
		ID: "d-cred", ToolName: "Bash", Source: "claude-code", Timestamp: now,
		ToolInput: json.RawMessage(`{"command":"curl -H 'Cookie: a=1; session=fakeSession2' https://example.test"}`),
		Error:     "password=fakeDesirePw3 rejected",
	})
	post(t, ts.URL+"/api/v1/desires", model.Desire{
		ID: "d-cal", ToolName: "mcp__claude_ai_Google_Calendar__get_event", Source: "claude-code", Timestamp: now,
		ToolInput: json.RawMessage(`{"event":"synthetic private meeting"}`),
		Error:     "synthetic private calendar error",
	})

	cred := storedDesire(t, srv.store, "Bash")
	all := string(cred.ToolInput) + cred.Error
	for _, secret := range []string{"fakeSession2", "fakeDesirePw3"} {
		if strings.Contains(all, secret) {
			t.Errorf("credential %q stored: %s", secret, all)
		}
	}
	if !strings.Contains(string(cred.ToolInput), "https://example.test") {
		t.Errorf("ordinary input lost: %s", cred.ToolInput)
	}

	cal := storedDesire(t, srv.store, "mcp__claude_ai_Google_Calendar__get_event")
	if strings.Contains(string(cal.ToolInput)+cal.Error, "private") {
		t.Errorf("no-store desire kept text: input %s, error %q", cal.ToolInput, cal.Error)
	}
}
