// Package model defines core types for desire-path: desires (failed tool calls),
// paths (aggregated patterns), and aliases (tool name mappings).
package model

import (
	"encoding/json"
	"time"
)

// Desire categories classify the nature of a failed tool call.
const (
	// CategoryArgumentDesire records an idiom expectation requiring verification.
	CategoryArgumentDesire = "argument-desire"

	// CategoryEnvNeed indicates a missing command or tool that could be installed.
	CategoryEnvNeed = "env-need"

	// CategoryTurnPattern indicates a recurring multi-tool turn pattern that
	// signals the agent's intent didn't map cleanly to available tools.
	CategoryTurnPattern = "turn-pattern"

	// Explicit capability feedback; none of these grants authority.
	CategoryMissingCommand = "missing-command"
	CategoryRejectedCall   = "rejected-call"
	CategoryAccessRequest  = "access-request"

	// CategoryWrongArgument is derived, never producer-supplied: the call that
	// recovered a failure used the same argument keys with different values.
	CategoryWrongArgument = "wrong-argument"
)

// ValidDesireCategory keeps producer-supplied categories finite.
func ValidDesireCategory(category string) bool {
	switch category {
	case CategoryArgumentDesire, CategoryEnvNeed, CategoryTurnPattern, CategoryMissingCommand, CategoryRejectedCall, CategoryAccessRequest:
		return true
	}
	return false
}

// Desire represents a single failed tool call from an AI coding assistant.
type Desire struct {
	ID        string          `json:"id"`
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input,omitempty"`
	Error     string          `json:"error"`
	Category  string          `json:"category,omitempty"`
	Source    string          `json:"source,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	CWD       string          `json:"cwd,omitempty"`
	Timestamp time.Time       `json:"timestamp"`
	Metadata  json.RawMessage `json:"metadata,omitempty"`
}

// Path represents an aggregated pattern of repeated desires.
type Path struct {
	ID        string    `json:"id"`
	Pattern   string    `json:"pattern"`
	Count     int       `json:"count"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	AliasTo   string    `json:"alias_to,omitempty"`
}

// Alias maps a hallucinated tool name to a real tool, or defines a parameter
// correction rule scoped to a specific tool and parameter.
//
// When Tool and Param are empty, this is a tool-name alias (original behavior):
// the From pattern matches against the tool_name field and blocks with exit 2.
//
// When Tool and Param are set, this is a parameter correction rule: it matches
// against a specific parameter value within calls to that tool.
type Alias struct {
	From      string    `json:"from"`
	To        string    `json:"to"`
	Tool      string    `json:"tool,omitempty"`       // target tool ("" = tool-name alias)
	Param     string    `json:"param,omitempty"`      // target parameter
	Command   string    `json:"command,omitempty"`    // target CLI command (e.g., "scp")
	MatchKind string    `json:"match_kind,omitempty"` // "flag", "literal", "command", "regex"
	Message   string    `json:"message,omitempty"`    // custom explanation
	CreatedAt time.Time `json:"created_at"`
}

// IsToolNameAlias returns true if this alias is a simple tool-name mapping.
func (a Alias) IsToolNameAlias() bool {
	return a.Tool == "" && a.Param == ""
}

// Invocation represents a single tool invocation from any source plugin.
type Invocation struct {
	ID           string          `json:"id"`
	Source       string          `json:"source"`
	InstanceID   string          `json:"instance_id,omitempty"`
	HostID       string          `json:"host_id,omitempty"`
	ToolName     string          `json:"tool_name"`
	IsError      bool            `json:"is_error"`
	Error        string          `json:"error,omitempty"`
	CWD          string          `json:"cwd,omitempty"`
	Timestamp    time.Time       `json:"timestamp"`
	Metadata     json.RawMessage `json:"metadata,omitempty"`
	TurnID       string          `json:"turn_id,omitempty"`
	TurnSequence int             `json:"turn_sequence"`
	TurnLength   int             `json:"turn_length"`
	// ToolInput is carried for recovery detection only; the invocations
	// table does not persist it.
	ToolInput json.RawMessage `json:"tool_input,omitempty"`
}

// Recovery represents a detected recovery event — when a previously-failing
// tool call pattern succeeds.
type Recovery struct {
	ID        string    `json:"id"`
	ToolName  string    `json:"tool_name"`
	DesireID  string    `json:"desire_id"`
	Timestamp time.Time `json:"timestamp"`
	// ToolInput is the recovering call's input, kept as failed inputs are.
	ToolInput json.RawMessage `json:"tool_input,omitempty"`
	// ChangedKeys lists the argument keys whose values differ from the
	// failed call, including keys present in only one of the two.
	ChangedKeys []string `json:"changed_keys,omitempty"`
	// Category is CategoryWrongArgument when only argument values changed.
	Category string `json:"category,omitempty"`
}

// RecoveryStat holds aggregated recovery counts per tool.
type RecoveryStat struct {
	ToolName     string    `json:"tool_name"`
	Count        int       `json:"count"`
	LastRecovery time.Time `json:"last_recovery"`
}

// DocMapping links documentation to a tool failure pattern.
// When an agent struggles with a tool (repeated failures), matching
// doc mappings surface relevant documentation.
type DocMapping struct {
	ID         string    `json:"id"`
	Pattern    string    `json:"pattern"`     // tool_name or error pattern (glob/regex)
	Tool       string    `json:"tool"`        // specific tool name filter
	DocPath    string    `json:"doc_path"`    // path to doc file or URL
	DocExcerpt string    `json:"doc_excerpt"` // optional inline excerpt (max 500 chars)
	MatchCount int       `json:"match_count"` // how many times this mapping has been triggered
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// StrugglingTool represents a tool with high failure rates.
type StrugglingTool struct {
	ToolName    string  `json:"tool_name"`
	Failures    int     `json:"failures"`
	Total       int     `json:"total"`
	FailureRate float64 `json:"failure_rate"`
	Sessions    int     `json:"sessions"` // distinct sessions with failures
	HasDoc      bool    `json:"has_doc"`  // whether a doc mapping exists
}
