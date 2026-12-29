package cli

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scbrown/desire-path/internal/store"
)

func TestAgyIngest(t *testing.T) {
	resetFlags(t)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("DP_HOOK_SPOOL", "0")
	t.Setenv("DP_QUIPU_REVIEW", "0")
	oldCfg, oldDB, oldStdin := configPath, dbPath, os.Stdin
	t.Cleanup(func() { configPath, dbPath, os.Stdin = oldCfg, oldDB, oldStdin })
	configPath, dbPath = filepath.Join(dir, "config.toml"), filepath.Join(dir, "dp.db")
	if err := prepareStore(); err != nil {
		t.Fatal(err)
	}
	const common = `"session_id":"s1","cwd":"/work","transcript_path":null,"prompt":"private-prompt","stop_hook_active":false,"tool_name":"Bash",`
	cmdToken, respToken := rand.Text(), rand.Text()
	header := "Authorization: Bearer " + cmdToken
	for _, payload := range []string{
		`{` + common + `"hook_event_name":"PostToolUse","tool_input":{"command":"true","cwd":"/work"},"tool_response":{"error":""}}`,
		fmt.Sprintf(`{`+common+`"hook_event_name":"PostToolUseFailure","tool_use_id":"c2","tool_input":{"command":"curl -H '%s'","cwd":"/work"},"tool_response":{"error":"denied Authorization: Bearer %s"}}`, header, respToken),
		`{` + common + `"hook_event_name":"PostToolUse","tool_input":{},"tool_response":{"error":[]}}`,
	} {
		_, err := runIngestHook(t, "agy", payload)
		if closeErr := os.Stdin.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		os.Stdin = oldStdin
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := store.NewReadOnly(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	invs, err := s.ListInvocations(t.Context(), store.InvocationOpts{})
	if err != nil {
		t.Fatal(err)
	}
	ds, err := s.ListDesires(t.Context(), store.ListOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(invs) != 2 || len(ds) != 1 {
		t.Fatalf("got %d invocations and %d desires", len(invs), len(ds))
	}
	d := ds[0]
	if d.Source != "agy" || d.SessionID != "s1" || d.ToolName != "Bash" || d.CWD != "/work" || !strings.HasPrefix(d.Error, "denied") || !strings.Contains(string(d.Metadata), `"tool_use_id":"c2"`) {
		t.Fatalf("wrong desire: %+v", d)
	}
	failures := 0
	for _, inv := range invs {
		if inv.Source != "agy" || inv.InstanceID != "s1" || inv.ToolName != "Bash" || inv.CWD != "/work" {
			t.Fatalf("wrong invocation: %+v", inv)
		}
		if inv.IsError {
			failures++
			if inv.Error != d.Error || string(inv.Metadata) != string(d.Metadata) {
				t.Fatal("failure attribution differs")
			}
		}
	}
	if failures != 1 {
		t.Fatalf("got %d failures", failures)
	}
	data, err := json.Marshal([]any{invs, ds})
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"private-prompt", cmdToken, respToken} {
		if strings.Contains(string(data), private) {
			t.Fatal("private text persisted")
		}
	}
}
