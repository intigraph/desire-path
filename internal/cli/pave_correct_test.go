package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/store"
)

func TestPaveCorrectNoMatch(t *testing.T) {
	db := filepath.Join(t.TempDir(), "test.db")
	s, err := store.New(db)
	if err != nil {
		t.Fatal(err)
	}
	// Rule for scp, but we send a different command.
	if err := s.SetAlias(context.Background(), model.Alias{
		From: "r", To: "R", Tool: "Bash", Param: "command", Command: "scp", MatchKind: "flag",
	}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	dbPath = db

	payload := `{"tool_name":"Bash","tool_input":{"command":"ls -la"},"error":"ls: cannot access '/nowhere': No such file or directory"}`
	stdin := strings.NewReader(payload)

	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	err = runPaveCorrect(stdin)

	w.Close()
	os.Stdout = oldStdout

	if err != nil {
		t.Fatalf("runPaveCorrect: %v", err)
	}

	var buf bytes.Buffer
	buf.ReadFrom(r)
	output := buf.String()

	if output != "" {
		t.Errorf("expected no output for non-matching command, got: %s", output)
	}
}

func TestPaveCorrectNonBashTool(t *testing.T) {
	db := filepath.Join(t.TempDir(), "test.db")
	s, err := store.New(db)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	dbPath = db

	// Read tool failures are not handled by pave-correct.
	payload := `{"tool_name":"Read","tool_input":{"file_path":"/tmp/nofile"},"error":"file not found"}`
	stdin := strings.NewReader(payload)

	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	err = runPaveCorrect(stdin)

	w.Close()
	os.Stdout = oldStdout

	if err != nil {
		t.Fatalf("runPaveCorrect: %v", err)
	}

	var buf bytes.Buffer
	buf.ReadFrom(r)
	if buf.String() != "" {
		t.Errorf("expected no output for non-Bash tool, got: %s", buf.String())
	}
}

func TestPaveCorrectInjectOnly(t *testing.T) {
	db := filepath.Join(t.TempDir(), "test.db")
	s, err := store.New(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAlias(context.Background(), model.Alias{
		From: "r", To: "R", Tool: "Bash", Param: "command", Command: "scp", MatchKind: "flag",
	}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	dbPath = db

	// Ensure auto_correct is off.
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.toml")
	cfg := &config.Config{AutoCorrect: false}
	if err := cfg.SaveTo(cfgPath); err != nil {
		t.Fatal(err)
	}
	configPath = cfgPath
	defer func() { configPath = config.Path() }()

	payload := `{"tool_name":"Bash","tool_input":{"command":"scp -r file.txt host:/"},"error":"unknown flag: -r"}`
	stdin := strings.NewReader(payload)

	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	err = runPaveCorrect(stdin)

	w.Close()
	os.Stdout = oldStdout

	if err != nil {
		t.Fatalf("runPaveCorrect: %v", err)
	}

	var buf bytes.Buffer
	buf.ReadFrom(r)

	var result postFailureOutput
	if err := json.Unmarshal(buf.Bytes(), &result); err != nil {
		t.Fatalf("unmarshal: %v\noutput: %s", err, buf.String())
	}

	ctx := result.HookSpecificOutput.AdditionalContext
	if !strings.Contains(ctx, "Auto-correction available") {
		t.Errorf("expected 'Auto-correction available' in context, got: %s", ctx)
	}
	if !strings.Contains(ctx, "Corrected command:") {
		t.Errorf("expected 'Corrected command:' in context, got: %s", ctx)
	}
	// Should NOT contain "Auto-executed" since auto_correct is off.
	if strings.Contains(ctx, "Auto-executed") {
		t.Errorf("should not auto-execute when auto_correct is off, got: %s", ctx)
	}
}

func TestPaveCorrectAutoExecute(t *testing.T) {
	db := filepath.Join(t.TempDir(), "test.db")
	s, err := store.New(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAlias(context.Background(), model.Alias{
		From: "grep", To: "echo", Tool: "Bash", Param: "command", Command: "grep", MatchKind: "command",
		Message: "test substitution",
	}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	dbPath = db

	// Enable auto_correct.
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.toml")
	cfg := &config.Config{AutoCorrect: true}
	if err := cfg.SaveTo(cfgPath); err != nil {
		t.Fatal(err)
	}
	configPath = cfgPath
	defer func() { configPath = config.Path() }()

	payload := `{"tool_name":"Bash","tool_input":{"command":"grep hello world"},"error":"grep: world: No such file or directory"}`
	stdin := strings.NewReader(payload)

	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	err = runPaveCorrect(stdin)

	w.Close()
	os.Stdout = oldStdout

	if err != nil {
		t.Fatalf("runPaveCorrect: %v", err)
	}

	var buf bytes.Buffer
	buf.ReadFrom(r)

	var result postFailureOutput
	if err := json.Unmarshal(buf.Bytes(), &result); err != nil {
		t.Fatalf("unmarshal: %v\noutput: %s", err, buf.String())
	}

	ctx := result.HookSpecificOutput.AdditionalContext
	if !strings.Contains(ctx, "Auto-correction available") {
		t.Errorf("expected correction description, got: %s", ctx)
	}
	if !strings.Contains(ctx, "Auto-executed corrected command") {
		t.Errorf("expected 'Auto-executed' in context, got: %s", ctx)
	}
	if !strings.Contains(ctx, "Result:") {
		t.Errorf("expected 'Result:' in context, got: %s", ctx)
	}
	// The corrected command is "echo hello world", so output should contain "hello world".
	if !strings.Contains(ctx, "hello world") {
		t.Errorf("expected 'hello world' in result, got: %s", ctx)
	}
}

func TestPaveCorrectInvalidJSON(t *testing.T) {
	db := filepath.Join(t.TempDir(), "test.db")
	s, err := store.New(db)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	dbPath = db

	stdin := strings.NewReader("not json")
	err = runPaveCorrect(stdin)
	if err != nil {
		t.Fatalf("expected nil for invalid JSON, got: %v", err)
	}
}

func TestPaveCorrectCommandRegistered(t *testing.T) {
	rootCmd.SetArgs([]string{"pave-correct", "--help"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("pave-correct help: %v", err)
	}
}

// The two rules mined from the real desire corpus both key on the command name
// `bd`, and one of them REPLACES that name. Applied in DB order they compose or
// not depending on which row came back first, and the failure is silent: the
// caller gets a plausible half-correction. Both orders must produce the same
// fully-composed command.
func TestRulesComposeRegardlessOfStoredOrder(t *testing.T) {
	substitute := model.Alias{Tool: "Bash", Param: "command", MatchKind: "command", Command: "bd", From: "bd", To: "br"}
	literal := model.Alias{Tool: "Bash", Param: "command", MatchKind: "literal", Command: "bd", From: "comment", To: "comments add"}
	input := map[string]interface{}{"command": "bd comment aegis-1 -m hello"}
	want := "br comments add aegis-1 -m hello"

	for _, tc := range []struct {
		name  string
		rules []model.Alias
	}{
		{"narrow first", []model.Alias{literal, substitute}},
		{"substitution first", []model.Alias{substitute, literal}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := applyRules(input, tc.rules)
			if len(got) != 1 {
				t.Fatalf("got %d corrections, want 1: %+v", len(got), got)
			}
			if got[0].newValue != want {
				t.Fatalf("corrected to %q, want %q", got[0].newValue, want)
			}
		})
	}
}

// runPaveCorrectWith stores one tool-name alias for tool, then runs
// pave-correct on payload with the given config and returns the stored
// correction desires. All credentials are synthetic.
func runPaveCorrectWith(t *testing.T, tool string, cfg *config.Config, payload string) []model.Desire {
	t.Helper()
	db := filepath.Join(t.TempDir(), "test.db")
	s, err := store.New(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAlias(context.Background(), model.Alias{From: tool, To: tool + "_v2"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	oldDB := dbPath
	dbPath = db
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := cfg.SaveTo(cfgPath); err != nil {
		t.Fatal(err)
	}
	configPath = cfgPath
	t.Cleanup(func() { configPath, dbPath = config.Path(), oldDB })

	oldStdout := os.Stdout
	// The reading end stays open until the command has written: an unused one
	// is closed by the garbage collector.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	os.Stdout = w
	err = runPaveCorrect(strings.NewReader(payload))
	w.Close()
	os.Stdout = oldStdout
	if err != nil {
		t.Fatalf("runPaveCorrect: %v", err)
	}

	s, err = store.New(db)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	desires, err := s.ListDesires(context.Background(), store.ListOpts{})
	if err != nil {
		t.Fatal(err)
	}
	var out []model.Desire
	for _, d := range desires {
		if d.Category == "correction" {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		t.Fatal("no correction desire recorded")
	}
	return out
}

func TestPaveCorrectRedactsStoredError(t *testing.T) {
	payload := `{"tool_name":"fetch_page","tool_input":{"url":"https://example.test"},` +
		`"error":"401 Authorization: Bearer fakePaveToken0123456789 for ?key=fakePaveKey1"}`
	for _, d := range runPaveCorrectWith(t, "fetch_page", &config.Config{}, payload) {
		blob := d.Error + string(d.ToolInput) + string(d.Metadata)
		if strings.Contains(blob, "fakePaveToken0123456789") {
			t.Errorf("credential stored on correction desire: %s", blob)
		}
		if !strings.Contains(d.Error, "401") {
			t.Errorf("error text lost: %q", d.Error)
		}
	}
}

func TestPaveCorrectNoStoreToolKeepsNoText(t *testing.T) {
	payload := `{"tool_name":"mcp__synthetic_mail__get_thread","tool_input":{"thread_id":"t1"},` +
		`"error":"thread synthetic private subject not found"}`
	cfg := &config.Config{}
	for _, d := range runPaveCorrectWith(t, "mcp__synthetic_mail__get_thread", cfg, payload) {
		blob := d.Error + string(d.ToolInput) + string(d.Metadata)
		if strings.Contains(blob, "synthetic private subject") {
			t.Errorf("no-store tool error text stored: %s", blob)
		}
		if !strings.Contains(string(d.Metadata), `"no_store"`) {
			t.Errorf("no_store marker missing: %s", d.Metadata)
		}
	}
}
