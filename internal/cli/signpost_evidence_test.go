package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/signpost"
)

func cleanSignpostEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"DP_SIGNPOST_LOG", "SHANTY_ROOT"} {
		value, present := os.LookupEnv(key)
		os.Unsetenv(key)
		t.Cleanup(func() {
			if present {
				os.Setenv(key, value)
			} else {
				os.Unsetenv(key)
			}
		})
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
}

func TestSignpostEvidenceSharesConfiguredLogAcrossLayouts(t *testing.T) {
	for _, layout := range []string{"gt/shantytown/.shanty", "workspace/.shanty"} {
		for _, route := range []string{"env", "pointer"} {
			t.Run(layout+"/"+route, func(t *testing.T) {
				cleanSignpostEnv(t)
				root := filepath.Join(os.Getenv("HOME"), filepath.FromSlash(layout))
				if route == "env" {
					t.Setenv("SHANTY_ROOT", root)
				} else {
					pointer := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "shantytown", "root")
					os.MkdirAll(filepath.Dir(pointer), 0700)
					if err := os.WriteFile(pointer, []byte(root+"\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				want := filepath.Join(root, "logs", "dp-signpost-events.jsonl")
				if got := signpostLogPath(true); got != want {
					t.Fatalf("log=%q want %q", got, want)
				}
				stamp := time.Unix(1795773600, 0).UTC()
				if err := signpost.AppendEvent(signpostLogPath(true), signpost.Event{Timestamp: stamp}); err != nil {
					t.Fatal(err)
				}
				got, err := signpostEvidenceTime(want)
				if err != nil || got != stamp.Unix() {
					t.Fatalf("timestamp=%d err=%v", got, err)
				}
			})
		}
	}
}

func TestSignpostLogOverrideOptOutAndStandalone(t *testing.T) {
	cleanSignpostEnv(t)
	if signpostLogPath(false) != "" {
		t.Fatal("standalone logging changed")
	}
	t.Setenv("SHANTY_ROOT", filepath.Join(os.Getenv("HOME"), "workspace/.shanty"))
	t.Setenv("DP_SIGNPOST_LOG", "/tmp/custom-events.jsonl")
	if signpostLogPath(false) != "/tmp/custom-events.jsonl" {
		t.Fatal("override lost")
	}
	t.Setenv("DP_SIGNPOST_LOG", "")
	if signpostLogPath(false) != "" {
		t.Fatal("explicit opt-out lost")
	}
}

func TestSignpostEvidenceIsBoundedAndRejectsMissingOrMalformed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if _, err := signpostEvidenceTime(path); err == nil {
		t.Fatal("missing log accepted")
	}
	raw := "{\"timestamp\":\"2026-11-27T10:00:00Z\"}\n" + strings.Repeat("x", 262144) + "\ninvalid\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := signpostEvidenceTime(path); err == nil {
		t.Fatal("out-of-bound receipt accepted")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("{\"timestamp\":\"2026-11-27T10:00:00Z\"}\n")
	f.Close()
	if got, err := signpostEvidenceTime(path); err != nil || got != 1795773600 {
		t.Fatalf("%d %v", got, err)
	}
}

func TestSignpostBundleUsesSharedEvidenceCommand(t *testing.T) {
	for _, raw := range HookBundle()["hooks"].([]any) {
		h := raw.(map[string]any)
		if h["event"] == "PostToolUse" && h["matcher"] == "Bash" {
			if h["evidence"].(map[string]any)["command"] != "dp hooks signpost-evidence --shanty-log" {
				t.Fatal("bundle uses a different reader")
			}
			return
		}
	}
	t.Fatal("signpost evidence missing")
}

// vati has a Claude-only override; bundle writers and evidence must not split.
func TestBundleLogIsIdenticalWithClaudeOverrideAndWithoutCodexOverride(t *testing.T) {
	cleanSignpostEnv(t)
	root := filepath.Join(os.Getenv("HOME"), "gt/shantytown/.shanty")
	t.Setenv("SHANTY_ROOT", root)
	want := filepath.Join(root, "logs", "dp-signpost-events.jsonl")
	t.Setenv("DP_SIGNPOST_LOG", filepath.Join(os.Getenv("HOME"), ".local/log/legacy.jsonl"))
	claude := signpostLogPath(true)
	os.Unsetenv("DP_SIGNPOST_LOG")
	codex := signpostLogPath(true)
	if claude != want || codex != want {
		t.Fatalf("Claude=%q Codex=%q want %q", claude, codex, want)
	}
	if signpostLogPath(false) != "" {
		t.Fatal("root discovery enabled bare writer logging")
	}
	for _, raw := range HookBundle()["hooks"].([]any) {
		h := raw.(map[string]any)
		command, _ := h["command"].(string)
		if strings.HasPrefix(command, "dp signpost") && !strings.HasPrefix(command, "dp signpost-prefetch") && command != "dp signpost --shanty-log" {
			t.Fatalf("hook did not opt in explicitly: %s", command)
		}
	}
}

func TestSignpostEvidenceAfterRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	old := []byte("{\"timestamp\":\"2026-11-27T10:00:00Z\"}\n")
	raw := strings.Repeat(string(old), signpost.EventLogMaxBytes/len(old))
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	if err := signpost.AppendEvent(path, signpost.Event{Timestamp: stamp}); err != nil {
		t.Fatal(err)
	}
	if got, err := signpostEvidenceTime(path); err != nil || got != stamp.Unix() {
		t.Fatalf("receipt=%d err=%v", got, err)
	}
	if got, err := signpostEvidenceTime(path + ".1"); err != nil || got != 1795773600 {
		t.Fatalf("archive receipt=%d err=%v", got, err)
	}
}
