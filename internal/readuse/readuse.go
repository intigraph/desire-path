// Package readuse is the one classifier of Quipu reads, shared by ingest
// (which keeps a read's input) and entity-use (which exports what reads
// returned). Every name it matches comes from the [entity_use] configuration;
// with none configured, no call is a read and no job is attributed beyond
// the neutral DP_AGENT and DP_TASK variables.
package readuse

import (
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/scbrown/desire-path/internal/config"
)

// Neutral defaults.
const (
	DefaultAgentEnv = "DP_AGENT"
	DefaultTaskEnv  = "DP_TASK"
)

// DefaultJobRecord is the job-record shape used when none is configured.
var DefaultJobRecord = config.JobRecordFields{JobID: "job_id", Seed: "seed", Attempt: "attempt", Sessions: "sessions[]"}

// maxEnv bounds an attribution value; these are declared labels, not
// authentication, so an implausibly long one is dropped.
const maxEnv = 200

// Classifier decides which calls are reads and how a job is named.
type Classifier struct {
	Enabled      bool
	agentEnv     string
	taskEnv      string
	taskPrefixes []string
	item         *regexp.Regexp
	readTools    []string
	writeTools   []string
	programs     []string
	JobRecord    config.JobRecordFields
}

// Default is the classifier with no configuration.
func Default() *Classifier {
	c, _ := New(nil)
	return c
}

// New builds a classifier from the configuration, filling neutral defaults.
func New(cfg *config.EntityUse) (*Classifier, error) {
	if cfg == nil {
		cfg = &config.EntityUse{}
	}
	c := &Classifier{
		Enabled:      cfg.Enabled,
		agentEnv:     or(cfg.AgentEnv, DefaultAgentEnv),
		taskEnv:      or(cfg.TaskEnv, DefaultTaskEnv),
		taskPrefixes: cfg.TaskPrefixes,
		programs:     cfg.ReadPrograms,
		JobRecord: config.JobRecordFields{
			JobID:    or(cfg.JobRecord.JobID, DefaultJobRecord.JobID),
			Seed:     or(cfg.JobRecord.Seed, DefaultJobRecord.Seed),
			Attempt:  or(cfg.JobRecord.Attempt, DefaultJobRecord.Attempt),
			Sessions: or(cfg.JobRecord.Sessions, DefaultJobRecord.Sessions),
		},
	}
	if cfg.ItemPattern != "" {
		re, err := regexp.Compile(cfg.ItemPattern)
		if err != nil {
			return nil, fmt.Errorf("entity_use.item_pattern: %w", err)
		}
		c.item = re
	}
	var err error
	if c.readTools, err = globs("read_tools", cfg.ReadTools); err != nil {
		return nil, err
	}
	if c.writeTools, err = globs("write_tools", cfg.WriteTools); err != nil {
		return nil, err
	}
	return c, nil
}

func or(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func globs(key string, in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	for _, p := range in {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if _, err := path.Match(p, ""); err != nil {
			return nil, fmt.Errorf("entity_use.%s: bad pattern %q: %w", key, p, err)
		}
		out = append(out, p)
	}
	return out, nil
}

func matchAny(patterns []string, name string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}

// IsRead reports whether a call is a Quipu read: a tool matching a read
// pattern and no write pattern, or a shell call whose parsed programs
// (command_argv0) include a read program.
func (c *Classifier) IsRead(toolName string, argv0 []string) bool {
	if c.IsReadTool(toolName) {
		return true
	}
	for _, name := range argv0 {
		for _, p := range c.programs {
			if name == p {
				return true
			}
		}
	}
	return false
}

// IsReadTool reports whether a tool name alone is a read.
func (c *Classifier) IsReadTool(toolName string) bool {
	lower := strings.ToLower(toolName)
	return matchAny(c.readTools, lower) && !matchAny(c.writeTools, lower)
}

// ReadTools returns the lowercased read globs, for a store prefilter.
func (c *Classifier) ReadTools() []string { return c.readTools }

// Programs returns the read programs, for a store prefilter.
func (c *Classifier) Programs() []string { return c.programs }

// ItemPattern returns the work-item id pattern, or nil when none is set.
func (c *Classifier) ItemPattern() *regexp.Regexp { return c.item }

// Attribution reads the job's agent and task from the environment.
func (c *Classifier) Attribution() (agent, task string) {
	return boundedEnv(c.agentEnv), boundedEnv(c.taskEnv)
}

// Seed returns the work item of a task: the task with the first configured
// prefix it carries removed.
func (c *Classifier) Seed(task string) string {
	for _, p := range c.taskPrefixes {
		if p != "" && strings.HasPrefix(task, p) {
			return strings.TrimPrefix(task, p)
		}
	}
	return task
}

func boundedEnv(key string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if len(v) > maxEnv {
		return ""
	}
	return v
}
