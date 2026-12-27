package config

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLoadMissingFile(t *testing.T) {
	cfg, err := LoadFrom(filepath.Join(t.TempDir(), "nonexistent.toml"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.DBPath != "" || cfg.DefaultSource != "" || cfg.DefaultFormat != "" || cfg.StoreMode != "" || cfg.RemoteURL != "" || len(cfg.KnownTools) != 0 || len(cfg.TrackTools) != 0 {
		t.Fatalf("expected empty config, got %+v", cfg)
	}
}

func TestSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subdir", "config.toml")
	cfg := &Config{
		DBPath:        "/custom/path.db",
		DefaultSource: "claude-code",
		KnownTools:    []string{"Read", "Write", "Bash"},
		DefaultFormat: "json",
		StoreMode:     "remote",
		RemoteURL:     "http://localhost:7273",
	}
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.DBPath != cfg.DBPath {
		t.Errorf("db_path: got %q, want %q", loaded.DBPath, cfg.DBPath)
	}
	if loaded.DefaultSource != cfg.DefaultSource {
		t.Errorf("default_source: got %q, want %q", loaded.DefaultSource, cfg.DefaultSource)
	}
	if loaded.DefaultFormat != cfg.DefaultFormat {
		t.Errorf("default_format: got %q, want %q", loaded.DefaultFormat, cfg.DefaultFormat)
	}
	if loaded.StoreMode != cfg.StoreMode {
		t.Errorf("store_mode: got %q, want %q", loaded.StoreMode, cfg.StoreMode)
	}
	if loaded.RemoteURL != cfg.RemoteURL {
		t.Errorf("remote_url: got %q, want %q", loaded.RemoteURL, cfg.RemoteURL)
	}
	if len(loaded.KnownTools) != 3 {
		t.Fatalf("known_tools: got %d items, want 3", len(loaded.KnownTools))
	}
	for i, want := range []string{"Read", "Write", "Bash"} {
		if loaded.KnownTools[i] != want {
			t.Errorf("known_tools[%d]: got %q, want %q", i, loaded.KnownTools[i], want)
		}
	}
}

func TestLoadInvalidTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.toml")
	if err := os.WriteFile(path, []byte("= invalid toml ["), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadFrom(path)
	if err == nil {
		t.Fatal("expected error for invalid TOML")
	}
}

func TestLoadFromJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	data := []byte(`{"db_path":"/legacy.db","default_source":"claude-code"}`)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("load JSON: %v", err)
	}
	if cfg.DBPath != "/legacy.db" {
		t.Errorf("db_path: got %q, want /legacy.db", cfg.DBPath)
	}
	if cfg.DefaultSource != "claude-code" {
		t.Errorf("default_source: got %q, want claude-code", cfg.DefaultSource)
	}
}

func TestLoadInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte("{invalid"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadFrom(path)
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestGetSet(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
		want  string
	}{
		{"db_path", "db_path", "/tmp/test.db", "/tmp/test.db"},
		{"default_source", "default_source", "claude-code", "claude-code"},
		{"default_format table", "default_format", "table", "table"},
		{"default_format json", "default_format", "json", "json"},
		{"known_tools", "known_tools", "Read,Write,Bash", "Read,Write,Bash"},
		{"known_tools empty", "known_tools", "", ""},
		{"track_tools", "track_tools", `["Read","Bash"]`, `["Read","Bash"]`},
		{"track_tools empty", "track_tools", "", ""},
		{"store_mode local", "store_mode", "local", "local"},
		{"store_mode remote", "store_mode", "remote", "remote"},
		{"store_mode empty", "store_mode", "", ""},
		{"remote_url", "remote_url", "http://localhost:7273", "http://localhost:7273"},
		{"remote_url empty", "remote_url", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{}
			if err := cfg.Set(tt.key, tt.value); err != nil {
				t.Fatalf("set: %v", err)
			}
			got, err := cfg.Get(tt.key)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGetUnknownKey(t *testing.T) {
	cfg := &Config{}
	_, err := cfg.Get("nonexistent")
	if err == nil {
		t.Fatal("expected error for unknown key")
	}
}

func TestSetUnknownKey(t *testing.T) {
	cfg := &Config{}
	err := cfg.Set("nonexistent", "value")
	if err == nil {
		t.Fatal("expected error for unknown key")
	}
}

func TestSetInvalidFormat(t *testing.T) {
	cfg := &Config{}
	err := cfg.Set("default_format", "xml")
	if err == nil {
		t.Fatal("expected error for invalid format")
	}
}

func TestSetInvalidStoreMode(t *testing.T) {
	cfg := &Config{}
	err := cfg.Set("store_mode", "cloud")
	if err == nil {
		t.Fatal("expected error for invalid store_mode")
	}
}

func TestValidKeys(t *testing.T) {
	keys := ValidKeys()
	if len(keys) != 14 {
		t.Fatalf("expected 14 keys, got %d", len(keys))
	}
	// Verify sorted order.
	for i := 1; i < len(keys); i++ {
		if keys[i] < keys[i-1] {
			t.Errorf("keys not sorted: %q before %q", keys[i-1], keys[i])
		}
	}
}

func TestTurnLengthThresholdGetSet(t *testing.T) {
	cfg := &Config{}

	// Default: returns empty (zero value).
	got, err := cfg.Get("turn_length_threshold")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != "" {
		t.Errorf("default: got %q, want empty", got)
	}

	// Set to valid value.
	if err := cfg.Set("turn_length_threshold", "10"); err != nil {
		t.Fatalf("set 10: %v", err)
	}
	got, _ = cfg.Get("turn_length_threshold")
	if got != "10" {
		t.Errorf("after set 10: got %q, want %q", got, "10")
	}

	// Reset to empty.
	if err := cfg.Set("turn_length_threshold", ""); err != nil {
		t.Fatalf("set empty: %v", err)
	}
	if cfg.TurnLengthThreshold != 0 {
		t.Errorf("after reset: got %d, want 0", cfg.TurnLengthThreshold)
	}

	// Invalid value.
	if err := cfg.Set("turn_length_threshold", "abc"); err == nil {
		t.Fatal("expected error for non-integer value")
	}

	// Negative value.
	if err := cfg.Set("turn_length_threshold", "-1"); err == nil {
		t.Fatal("expected error for negative value")
	}
}

func TestEffectiveTurnLengthThreshold(t *testing.T) {
	cfg := &Config{}
	if got := cfg.EffectiveTurnLengthThreshold(); got != DefaultTurnLengthThreshold {
		t.Errorf("default: got %d, want %d", got, DefaultTurnLengthThreshold)
	}

	cfg.TurnLengthThreshold = 10
	if got := cfg.EffectiveTurnLengthThreshold(); got != 10 {
		t.Errorf("custom: got %d, want 10", got)
	}
}

func TestSaveAndLoadTurnLengthThreshold(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := &Config{TurnLengthThreshold: 8}
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.TurnLengthThreshold != 8 {
		t.Errorf("turn_length_threshold: got %d, want 8", loaded.TurnLengthThreshold)
	}
}

func TestPath(t *testing.T) {
	p := Path()
	if p == "" {
		t.Fatal("Path() returned empty string")
	}
	// Should end with config.toml.
	if filepath.Base(p) != "config.toml" {
		t.Errorf("Path() = %q, want basename config.toml", p)
	}
	// Should contain .dp directory.
	if !filepath.IsAbs(p) {
		// If UserHomeDir fails, we get a relative path with .dp.
		if filepath.Dir(filepath.Dir(p)) != "." {
			t.Errorf("fallback Path() = %q, unexpected structure", p)
		}
	}
}

func TestSaveToCreatesDir(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "a", "b", "c", "config.toml")
	cfg := &Config{DBPath: "/test.db"}
	if err := cfg.SaveTo(nested); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	loaded, err := LoadFrom(nested)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if loaded.DBPath != "/test.db" {
		t.Errorf("DBPath = %q, want /test.db", loaded.DBPath)
	}
}

func TestSetFormatEmptyResetsToDefault(t *testing.T) {
	cfg := &Config{DefaultFormat: "json"}
	if err := cfg.Set("default_format", ""); err != nil {
		t.Fatalf("Set empty format: %v", err)
	}
	got, _ := cfg.Get("default_format")
	if got != "" {
		t.Errorf("default_format = %q, want empty", got)
	}
}

func TestSaveAndLoadEmptyConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := &Config{}
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if loaded.DBPath != "" || loaded.DefaultSource != "" || loaded.DefaultFormat != "" || loaded.StoreMode != "" || loaded.RemoteURL != "" || len(loaded.KnownTools) != 0 || len(loaded.TrackTools) != 0 {
		t.Errorf("expected all-empty config, got %+v", loaded)
	}
}

func TestSetTrackToolsInvalidJSON(t *testing.T) {
	cfg := &Config{}
	err := cfg.Set("track_tools", "not-json")
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestSetTrackToolsEmptyName(t *testing.T) {
	cfg := &Config{}
	err := cfg.Set("track_tools", `["Read","","Bash"]`)
	if err == nil {
		t.Fatal("expected error for empty tool name")
	}
}

func TestSetTrackToolsWhitespaceName(t *testing.T) {
	cfg := &Config{}
	err := cfg.Set("track_tools", `["Read","  ","Bash"]`)
	if err == nil {
		t.Fatal("expected error for whitespace-only tool name")
	}
}

func TestSaveAndLoadTrackTools(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := &Config{
		TrackTools: []string{"Read", "Bash"},
	}
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded.TrackTools) != 2 {
		t.Fatalf("track_tools: got %d items, want 2", len(loaded.TrackTools))
	}
	for i, want := range []string{"Read", "Bash"} {
		if loaded.TrackTools[i] != want {
			t.Errorf("track_tools[%d]: got %q, want %q", i, loaded.TrackTools[i], want)
		}
	}
}

func TestTrackToolsSetSaveLoadGet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := &Config{}

	// Set via JSON input (the Set interface).
	if err := cfg.Set("track_tools", `["Read","Bash","Write"]`); err != nil {
		t.Fatalf("set: %v", err)
	}

	// Save to TOML.
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("save: %v", err)
	}

	// Load from TOML.
	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	// Get via JSON output (the Get interface).
	got, err := loaded.Get("track_tools")
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	want := `["Read","Bash","Write"]`
	if got != want {
		t.Errorf("track_tools round-trip: got %q, want %q", got, want)
	}
}

func TestLoadFromReadError(t *testing.T) {
	// Try to read a directory as a file.
	dir := t.TempDir()
	_, err := LoadFrom(dir)
	if err == nil {
		t.Fatal("expected error when reading directory as file")
	}
}

func TestHookTimeLimitGetSet(t *testing.T) {
	cfg := &Config{}
	if err := cfg.Set("hook_time_limit", "750ms"); err != nil {
		t.Fatal(err)
	}
	if got, _ := cfg.Get("hook_time_limit"); got != "750ms" {
		t.Fatalf("got %q", got)
	}
	for _, bad := range []string{"soon", "0s", "-1s"} {
		if err := cfg.Set("hook_time_limit", bad); err == nil {
			t.Errorf("hook_time_limit accepted %q", bad)
		}
	}
	if err := cfg.Set("hook_time_limit", ""); err != nil || cfg.HookTimeLimit != "" {
		t.Fatalf("clearing failed: %v", err)
	}
}

func TestNoStoreKeys(t *testing.T) {
	var c Config
	if err := c.Set("no_store", `["mcp__*crm*","source:cursor"]`); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get("no_store"); got != `["mcp__*crm*","source:cursor"]` {
		t.Errorf("no_store = %s", got)
	}
	if err := c.Set("no_store", `["[bad"]`); err == nil {
		t.Error("bad glob accepted")
	}
	if err := c.Set("no_store_defaults", "maybe"); err == nil {
		t.Error("bad no_store_defaults accepted")
	}
	rule := c.NoStoreRule()
	if rule.Match("claude-code", "mcp__claude_ai_Gmail__get_thread") == "" {
		t.Error("defaults should apply unless turned off")
	}
	if rule.Match("claude-code", "mcp__acme_crm__get") != "mcp__*crm*" {
		t.Error("configured pattern not applied")
	}
	if err := c.Set("no_store_defaults", "off"); err != nil {
		t.Fatal(err)
	}
	if c.NoStoreRule().Match("claude-code", "mcp__claude_ai_Gmail__get_thread") != "" {
		t.Error("defaults applied though off")
	}
}

func TestResponseRetentionDays(t *testing.T) {
	var c Config
	if got, _ := c.Get("response_retention_days"); got != "" || c.ResponseRetentionDays != 0 {
		t.Fatalf("default = %q, %d; retention must be off by default", got, c.ResponseRetentionDays)
	}
	if err := c.Set("response_retention_days", "30"); err != nil || c.ResponseRetentionDays != 30 {
		t.Fatalf("set 30: %v, %d", err, c.ResponseRetentionDays)
	}
	if got, _ := c.Get("response_retention_days"); got != "30" {
		t.Errorf("get = %q", got)
	}
	for _, bad := range []string{"-1", "30d", "abc", "36501", "106751", "106752", "200000", strconv.Itoa(math.MaxInt), "99999999999999999999"} {
		if err := c.Set("response_retention_days", bad); err == nil || !strings.Contains(err.Error(), "36500") {
			t.Errorf("%q: %v; want an error that names the limit", bad, err)
		}
		if c.ResponseRetentionDays != 30 {
			t.Fatalf("refused %q changed the setting to %d", bad, c.ResponseRetentionDays)
		}
	}
	if err := c.Set("response_retention_days", "36500"); err != nil || c.ResponseRetentionDays != MaxResponseRetentionDays {
		t.Errorf("set the limit: %v, %d", err, c.ResponseRetentionDays)
	}
	if err := c.Set("response_retention_days", ""); err != nil || c.ResponseRetentionDays != 0 {
		t.Errorf("clear: %v, %d", err, c.ResponseRetentionDays)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	c.ResponseRetentionDays = 14
	if err := c.SaveTo(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadFrom(path)
	if err != nil || loaded.ResponseRetentionDays != 14 {
		t.Errorf("round trip: %v, %+v", err, loaded)
	}
}
