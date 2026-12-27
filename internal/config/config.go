// Package config handles reading and writing the dp configuration file (~/.dp/config.toml).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/scbrown/desire-path/internal/redact"
)

// DefaultTurnLengthThreshold is the default minimum tool call count for a turn
// to be considered "long". Used by dp turns and turn-pattern analysis.
const DefaultTurnLengthThreshold = 5

// Config holds dp configuration settings.
type Config struct {
	DBPath              string   `toml:"db_path,omitempty" json:"db_path,omitempty"`
	DefaultSource       string   `toml:"default_source,omitempty" json:"default_source,omitempty"`
	KnownTools          []string `toml:"known_tools,omitempty" json:"known_tools,omitempty"`
	TrackTools          []string `toml:"track_tools,omitempty" json:"track_tools,omitempty"`
	DefaultFormat       string   `toml:"default_format,omitempty" json:"default_format,omitempty"`
	StoreMode           string   `toml:"store_mode,omitempty" json:"store_mode,omitempty"`
	RemoteURL           string   `toml:"remote_url,omitempty" json:"remote_url,omitempty"`
	TurnLengthThreshold int      `toml:"turn_length_threshold,omitempty" json:"turn_length_threshold,omitempty"`
	AutoCorrect         bool     `toml:"auto_correct,omitempty" json:"auto_correct,omitempty"`
	HookTimeLimit       string   `toml:"hook_time_limit,omitempty" json:"hook_time_limit,omitempty"`
	// HookSpool lets a tool-call hook only put the call down; dp drain stores it.
	HookSpool bool `toml:"hook_spool,omitempty" json:"hook_spool,omitempty"`
	// NoStore are extra tool-name glob patterns (or "source:<name>") whose
	// calls are stored without input, response or error text.
	NoStore []string `toml:"no_store,omitempty" json:"no_store,omitempty"`
	// NoStoreDefaults is "off" to drop the built-in no-store patterns; empty
	// or "on" keeps them.
	NoStoreDefaults string `toml:"no_store_defaults,omitempty" json:"no_store_defaults,omitempty"`
	// ResponseRetentionDays is how many days dp prune keeps invocations'
	// response text. 0 (the default) keeps it for good.
	ResponseRetentionDays int `toml:"response_retention_days,omitempty" json:"response_retention_days,omitempty"`
	// EntityUse is the [entity_use] table. It is edited in config.toml, not
	// through dp config set.
	EntityUse *EntityUse `toml:"entity_use,omitempty" json:"entity_use,omitempty"`
}

// NoStoreRule returns the no-store rule this configuration describes.
func (c *Config) NoStoreRule() redact.NoStore {
	return redact.NewNoStore(c.NoStoreDefaults != "off", c.NoStore)
}

// EntityUse configures job attribution, Quipu read-input capture and the
// dp entity-use export. Every value that names another tool's shapes lives
// here, so dp carries none of them. An empty field takes the neutral default
// documented on it.
type EntityUse struct {
	// Enabled turns on dp entity-use. Off by default.
	Enabled bool `toml:"enabled,omitempty" json:"enabled,omitempty"`
	// AgentEnv and TaskEnv name the environment variables that carry the
	// job's agent and task to the hook process. Default DP_AGENT, DP_TASK.
	AgentEnv string `toml:"agent_env,omitempty" json:"agent_env,omitempty"`
	TaskEnv  string `toml:"task_env,omitempty" json:"task_env,omitempty"`
	// TaskPrefixes are stripped from a task to give its work item. Default none.
	TaskPrefixes []string `toml:"task_prefixes,omitempty" json:"task_prefixes,omitempty"`
	// ItemPattern is the work-item id regular expression. Default none: the
	// item extractor is off.
	ItemPattern string `toml:"item_pattern,omitempty" json:"item_pattern,omitempty"`
	// ReadTools and WriteTools are case-insensitive glob patterns over tool
	// names. A read is a tool matching a ReadTools pattern and no WriteTools
	// pattern. Default none: no tool is a read.
	ReadTools  []string `toml:"read_tools,omitempty" json:"read_tools,omitempty"`
	WriteTools []string `toml:"write_tools,omitempty" json:"write_tools,omitempty"`
	// ReadCommands is the closed allowlist of shell reads: a program and the
	// leading words of a read subcommand ("tool show", "tool comments
	// list"). A bare "curl" entry admits curl calls that pass the curl rule.
	// A shell call that matches no entry is not a read. Default none.
	ReadCommands []string `toml:"read_commands,omitempty" json:"read_commands,omitempty"`
	// Flags and ValueFlags list, per program, the flags a read call may
	// carry: ValueFlags take a value (--db x, --db=x), Flags do not. A call
	// with a flag in neither list is not a read. Default none.
	Flags      map[string][]string `toml:"flags,omitempty" json:"flags,omitempty"`
	ValueFlags map[string][]string `toml:"value_flags,omitempty" json:"value_flags,omitempty"`
	// ReadPaths are glob patterns over URL paths; a curl POST is a read only
	// when every URL it names matches one. Default none: no POST is a read.
	ReadPaths []string `toml:"read_paths,omitempty" json:"read_paths,omitempty"`
	// JobRecord gives the field paths of a job record for --jobs.
	JobRecord JobRecordFields `toml:"job_record,omitempty" json:"job_record,omitempty"`
}

// JobRecordFields are dotted paths into a job record; a segment ending in []
// iterates an array. Defaults: job_id, seed, attempt, sessions[].
type JobRecordFields struct {
	JobID    string `toml:"job_id,omitempty" json:"job_id,omitempty"`
	Seed     string `toml:"seed,omitempty" json:"seed,omitempty"`
	Attempt  string `toml:"attempt,omitempty" json:"attempt,omitempty"`
	Sessions string `toml:"sessions,omitempty" json:"sessions,omitempty"`
}

// EffectiveTurnLengthThreshold returns the configured threshold, or the default.
func (c *Config) EffectiveTurnLengthThreshold() int {
	if c.TurnLengthThreshold > 0 {
		return c.TurnLengthThreshold
	}
	return DefaultTurnLengthThreshold
}

// validKeys lists the allowed configuration keys.
var validKeys = map[string]bool{
	"auto_correct":            true,
	"db_path":                 true,
	"default_source":          true,
	"known_tools":             true,
	"track_tools":             true,
	"default_format":          true,
	"store_mode":              true,
	"remote_url":              true,
	"turn_length_threshold":   true,
	"hook_spool":              true,
	"hook_time_limit":         true,
	"no_store":                true,
	"no_store_defaults":       true,
	"response_retention_days": true,
}

// ValidKeys returns the sorted list of valid configuration keys.
func ValidKeys() []string {
	return []string{"auto_correct", "db_path", "default_format", "default_source", "hook_spool", "hook_time_limit", "known_tools", "no_store", "no_store_defaults", "remote_url", "response_retention_days", "store_mode", "track_tools", "turn_length_threshold"}
}

// Path returns the default config file path (~/.dp/config.toml).
func Path() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".dp", "config.toml")
	}
	return filepath.Join(home, ".dp", "config.toml")
}

// jsonPath returns the legacy JSON config path for backward compatibility.
func jsonPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".dp", "config.json")
	}
	return filepath.Join(home, ".dp", "config.json")
}

// Load reads the config from the default path. If the TOML file does not exist
// but a legacy JSON config (~/.dp/config.json) does, it migrates the JSON config
// to TOML automatically.
func Load() (*Config, error) {
	cfg, err := LoadFrom(Path())
	if err != nil {
		return nil, err
	}
	// If the TOML file didn't exist, check for legacy JSON config.
	if cfg.DBPath == "" && cfg.DefaultSource == "" && cfg.DefaultFormat == "" && cfg.StoreMode == "" && cfg.RemoteURL == "" && len(cfg.KnownTools) == 0 && len(cfg.TrackTools) == 0 {
		if _, statErr := os.Stat(Path()); errors.Is(statErr, os.ErrNotExist) {
			legacy := jsonPath()
			if _, legacyErr := os.Stat(legacy); legacyErr == nil {
				cfg, err = loadJSON(legacy)
				if err != nil {
					return nil, err
				}
				// Migrate: write TOML and remove JSON.
				if saveErr := cfg.SaveTo(Path()); saveErr == nil {
					os.Remove(legacy)
				}
				return cfg, nil
			}
		}
	}
	return cfg, nil
}

// LoadFrom reads the config from a specific path. Returns an empty Config if
// the file does not exist. Supports both TOML and JSON formats (detected by
// file extension; defaults to TOML).
func LoadFrom(path string) (*Config, error) {
	if filepath.Ext(path) == ".json" {
		return loadJSON(path)
	}
	return loadTOML(path)
}

// loadTOML reads a TOML config file.
func loadTOML(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Config{}, nil
		}
		return nil, fmt.Errorf("reading config: %w", err)
	}
	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	return &cfg, nil
}

// loadJSON reads a JSON config file (for backward compatibility).
func loadJSON(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Config{}, nil
		}
		return nil, fmt.Errorf("reading config: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	return &cfg, nil
}

// Save writes the config to the default path.
func (c *Config) Save() error {
	return c.SaveTo(Path())
}

// SaveTo writes the config to a specific path, creating parent directories as needed.
// Writes TOML format regardless of file extension.
func (c *Config) SaveTo(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating config directory: %w", err)
	}
	data, err := toml.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshaling config: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}
	return nil
}

// MaxResponseRetentionDays is the largest retention dp prune accepts, in the
// setting and in --days: 100 years. To keep responses for good, use 0.
const MaxResponseRetentionDays = 36500

// Get returns the string value of a configuration key.
func (c *Config) Get(key string) (string, error) {
	if !validKeys[key] {
		return "", fmt.Errorf("unknown config key %q (valid keys: %s)", key, strings.Join(ValidKeys(), ", "))
	}
	switch key {
	case "auto_correct":
		if c.AutoCorrect {
			return "true", nil
		}
		return "false", nil
	case "hook_spool":
		if c.HookSpool {
			return "true", nil
		}
		return "false", nil
	case "db_path":
		return c.DBPath, nil
	case "default_source":
		return c.DefaultSource, nil
	case "known_tools":
		return strings.Join(c.KnownTools, ","), nil
	case "track_tools":
		if len(c.TrackTools) == 0 {
			return "", nil
		}
		b, err := json.Marshal(c.TrackTools)
		if err != nil {
			return "", fmt.Errorf("marshaling track_tools: %w", err)
		}
		return string(b), nil
	case "default_format":
		return c.DefaultFormat, nil
	case "store_mode":
		return c.StoreMode, nil
	case "remote_url":
		return c.RemoteURL, nil
	case "hook_time_limit":
		return c.HookTimeLimit, nil
	case "no_store":
		if len(c.NoStore) == 0 {
			return "", nil
		}
		b, err := json.Marshal(c.NoStore)
		if err != nil {
			return "", fmt.Errorf("marshaling no_store: %w", err)
		}
		return string(b), nil
	case "no_store_defaults":
		return c.NoStoreDefaults, nil
	case "response_retention_days":
		if c.ResponseRetentionDays == 0 {
			return "", nil
		}
		return strconv.Itoa(c.ResponseRetentionDays), nil
	case "turn_length_threshold":
		if c.TurnLengthThreshold == 0 {
			return "", nil
		}
		return fmt.Sprintf("%d", c.TurnLengthThreshold), nil
	default:
		return "", fmt.Errorf("unknown config key %q", key)
	}
}

// Set assigns a value to a configuration key.
func (c *Config) Set(key, value string) error {
	if !validKeys[key] {
		return fmt.Errorf("unknown config key %q (valid keys: %s)", key, strings.Join(ValidKeys(), ", "))
	}
	switch key {
	case "auto_correct":
		switch value {
		case "true", "1", "on":
			c.AutoCorrect = true
		case "false", "0", "off", "":
			c.AutoCorrect = false
		default:
			return fmt.Errorf("auto_correct must be true or false, got %q", value)
		}
	case "hook_spool":
		switch value {
		case "true", "1", "on":
			c.HookSpool = true
		case "false", "0", "off", "":
			c.HookSpool = false
		default:
			return fmt.Errorf("hook_spool must be true or false, got %q", value)
		}
	case "db_path":
		c.DBPath = value
	case "default_source":
		c.DefaultSource = value
	case "known_tools":
		if value == "" {
			c.KnownTools = nil
		} else {
			c.KnownTools = strings.Split(value, ",")
		}
	case "track_tools":
		if value == "" {
			c.TrackTools = nil
		} else {
			var tools []string
			if err := json.Unmarshal([]byte(value), &tools); err != nil {
				return fmt.Errorf("track_tools must be a JSON array of strings, e.g. '[\"Read\",\"Bash\"]': %w", err)
			}
			for i, name := range tools {
				if strings.TrimSpace(name) == "" {
					return fmt.Errorf("track_tools[%d]: tool name must be non-empty", i)
				}
			}
			c.TrackTools = tools
		}
	case "default_format":
		if value != "" && value != "table" && value != "json" {
			return fmt.Errorf("default_format must be \"table\" or \"json\", got %q", value)
		}
		c.DefaultFormat = value
	case "store_mode":
		if value != "" && value != "local" && value != "remote" {
			return fmt.Errorf("store_mode must be \"local\" or \"remote\", got %q", value)
		}
		c.StoreMode = value
	case "remote_url":
		c.RemoteURL = value
	case "hook_time_limit":
		if value != "" {
			d, err := time.ParseDuration(value)
			if err != nil || d <= 0 {
				return fmt.Errorf("hook_time_limit must be a positive duration such as 1s or 750ms, got %q", value)
			}
		}
		c.HookTimeLimit = value
	case "no_store":
		if value == "" {
			c.NoStore = nil
			break
		}
		var patterns []string
		if err := json.Unmarshal([]byte(value), &patterns); err != nil {
			return fmt.Errorf("no_store must be a JSON array of patterns, e.g. '[\"mcp__*crm*\",\"source:cursor\"]': %w", err)
		}
		for i, p := range patterns {
			if strings.TrimSpace(p) == "" {
				return fmt.Errorf("no_store[%d]: pattern must be non-empty", i)
			}
			if _, err := path.Match(strings.TrimPrefix(p, "source:"), ""); err != nil {
				return fmt.Errorf("no_store[%d]: bad pattern %q: %w", i, p, err)
			}
		}
		c.NoStore = patterns
	case "no_store_defaults":
		if value != "" && value != "on" && value != "off" {
			return fmt.Errorf("no_store_defaults must be \"on\" or \"off\", got %q", value)
		}
		c.NoStoreDefaults = value
	case "response_retention_days":
		if value == "" {
			c.ResponseRetentionDays = 0
			break
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > MaxResponseRetentionDays {
			return fmt.Errorf("response_retention_days must be a whole number of days from 1 to %d, or 0 to keep responses for good, got %q", MaxResponseRetentionDays, value)
		}
		c.ResponseRetentionDays = n
	case "turn_length_threshold":
		if value == "" {
			c.TurnLengthThreshold = 0
		} else {
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return fmt.Errorf("turn_length_threshold must be a non-negative integer, got %q", value)
			}
			c.TurnLengthThreshold = n
		}
	}
	return nil
}
