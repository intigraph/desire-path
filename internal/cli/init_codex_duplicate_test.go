package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCodexToolUseConfig writes a config.toml that runs dp's Codex tool-use
// hook once, as a rendered hook bundle would.
func writeCodexToolUseConfig(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.toml")
	body := "[[hooks.PostToolUse]]\nmatcher = \".*\"\n\n[[hooks.PostToolUse.hooks]]\ntype = \"command\"\ncommand = \"dp adoption-hook --phase post\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runInitJSON(t *testing.T, name string) map[string]any {
	t.Helper()
	oldJSON := jsonOutput
	jsonOutput = true
	defer func() { jsonOutput = oldJSON }()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStdout, origStderr := os.Stdout, os.Stderr
	os.Stdout = w
	devnull, _ := os.Open(os.DevNull)
	os.Stderr = devnull
	defer func() { os.Stdout, os.Stderr = origStdout, origStderr; devnull.Close() }()
	errCh := make(chan error, 1)
	go func() { errCh <- runInit(name, false, "", nil); w.Close() }()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("runInit: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("output %q: %v", buf.String(), err)
	}
	return out
}

func TestInitCodexWarnsWhenARenderedBundleAlsoRecordsCalls(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", filepath.Join(tmp, "home"))
	t.Setenv("CODEX_HOME", "")
	work := t.TempDir()
	t.Chdir(work)
	// The bundle rendered into the project's Codex config.
	writeCodexToolUseConfig(t, filepath.Join(work, ".codex"))
	role := filepath.Join(".codex", "config.toml")

	out := runInitJSON(t, "codex")
	warnings, _ := out["warnings"].([]any)
	if len(warnings) != 1 {
		t.Fatalf("want one duplicate-hook warning, got %v", out)
	}
	w, _ := warnings[0].(string)
	if !strings.Contains(w, "recorded 2 times") || !strings.Contains(w, role) {
		t.Fatalf("warning should name the count and both files: %q", w)
	}
}

func TestInitCodexAloneDoesNotWarn(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", filepath.Join(tmp, "home"))
	t.Setenv("CODEX_HOME", "")
	t.Chdir(t.TempDir())

	out := runInitJSON(t, "codex")
	if _, ok := out["warnings"]; ok {
		t.Fatalf("a single hook must not warn: %v", out)
	}
	// Running init again finds its own hook and still does not warn.
	out = runInitJSON(t, "codex")
	if out["status"] != "already_configured" {
		t.Fatalf("second run: %v", out)
	}
	if _, ok := out["warnings"]; ok {
		t.Fatalf("init's own hook counted twice: %v", out)
	}
}

func TestCodexDuplicateWarningCountsTheProjectLayer(t *testing.T) {
	tmp := t.TempDir()
	user := writeCodexToolUseConfig(t, filepath.Join(tmp, "user"))
	project := writeCodexToolUseConfig(t, filepath.Join(tmp, "project", ".codex"))
	if w := codexDuplicateToolUseWarning([]string{user}); w != "" {
		t.Fatalf("one file, one hook: %q", w)
	}
	if w := codexDuplicateToolUseWarning([]string{user, project}); !strings.Contains(w, "recorded 2 times") {
		t.Fatalf("user plus project layer: %q", w)
	}
	t.Setenv("HOME", filepath.Join(tmp, "home"))
	t.Setenv("CODEX_HOME", filepath.Join(tmp, "user"))
	t.Chdir(filepath.Join(tmp, "project"))
	layers := codexConfigLayers(user)
	if len(layers) != 2 {
		t.Fatalf("the user config named twice must be read once, plus the project layer: %v", layers)
	}
	if w := codexDuplicateToolUseWarning(layers); !strings.Contains(w, "recorded 2 times") {
		t.Fatalf("CODEX_HOME plus project layer: %q", w)
	}
}

func TestCodexDuplicateWarningIgnoresHomeWhenCodexHomeIsSet(t *testing.T) {
	tmp := t.TempDir()
	writeCodexToolUseConfig(t, filepath.Join(tmp, "home", ".codex"))
	writeCodexToolUseConfig(t, filepath.Join(tmp, "role"))
	t.Setenv("HOME", filepath.Join(tmp, "home"))
	t.Setenv("CODEX_HOME", filepath.Join(tmp, "role"))
	t.Chdir(t.TempDir())
	// Codex reads CODEX_HOME in place of ~/.codex: one hook runs, not two.
	if w := codexDuplicateToolUseWarning(codexConfigLayers("")); w != "" {
		t.Fatalf("~/.codex is not read when CODEX_HOME is set: %q", w)
	}
}
