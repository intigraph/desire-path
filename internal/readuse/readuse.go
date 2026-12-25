// Package readuse is the one classifier of Quipu reads, shared by ingest
// (which keeps a read's input) and entity-use (which exports what reads
// returned). Every name it matches comes from the [entity_use] configuration;
// with none configured, no call is a read and no job is attributed beyond
// the neutral DP_AGENT and DP_TASK variables.
package readuse

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/scbrown/desire-path/internal/config"
	"mvdan.cc/sh/v3/syntax"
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
	writeCmds    [][]string
	readPaths    []string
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
	for _, w := range cfg.WriteCommands {
		if words := strings.Fields(w); len(words) > 0 {
			c.writeCmds = append(c.writeCmds, words)
		}
	}
	var err error
	if c.readPaths, err = globs("read_paths", cfg.ReadPaths); err != nil {
		return nil, err
	}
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
// (command_argv0) include a read program and whose command, read from input
// (the tool_input, with a "command" or "cmd" field), runs no write.
//
// A shell call is a write when any call of a read program in it is one:
//
//   - its leading words match a write_commands entry ("sd create" matches
//     sd --json create x, flags skipped);
//   - it is curl sending PUT, PATCH or DELETE;
//   - it is curl sending POST, set with -X/--request or implied by a body
//     (-d, --data*, --json, -F, --form*, -T), to a URL whose path matches no
//     read_paths glob. A POST with no URL dp can read is a write.
//
// A shell call whose command cannot be read or parsed is not a read, so its
// input is never kept and its response never counted.
func (c *Classifier) IsRead(toolName string, argv0 []string, input json.RawMessage) bool {
	if c.IsReadTool(toolName) {
		return true
	}
	if !c.namesReadProgram(argv0) {
		return false
	}
	calls, ok := shellCalls(input)
	if !ok {
		return false
	}
	read := false
	for _, words := range calls {
		if len(words) == 0 || !c.isProgram(path.Base(words[0])) {
			continue
		}
		if c.isWrite(words) {
			return false
		}
		read = true
	}
	return read
}

func (c *Classifier) namesReadProgram(argv0 []string) bool {
	for _, name := range argv0 {
		if c.isProgram(name) {
			return true
		}
	}
	return false
}

func (c *Classifier) isProgram(name string) bool {
	for _, p := range c.programs {
		if name == p {
			return true
		}
	}
	return false
}

// isWrite applies the write rules to one call's words.
func (c *Classifier) isWrite(words []string) bool {
	prog := path.Base(words[0])
	var args []string
	for _, w := range words[1:] {
		if !strings.HasPrefix(w, "-") {
			args = append(args, w)
		}
	}
	for _, wc := range c.writeCmds {
		if wc[0] != prog || len(args) < len(wc)-1 {
			continue
		}
		match := true
		for i, w := range wc[1:] {
			if args[i] != w {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	if prog == "curl" {
		return c.curlWrite(words[1:])
	}
	return false
}

// curlWrite reports whether a curl call's method and target make it a write.
func (c *Classifier) curlWrite(args []string) bool {
	method, body, get := "", false, false
	var urls []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch {
		case a == "-X" || a == "--request":
			method = next()
		case strings.HasPrefix(a, "--request="):
			method = strings.TrimPrefix(a, "--request=")
		case strings.HasPrefix(a, "-X") && !strings.HasPrefix(a, "--"):
			method = a[2:]
		case a == "-G" || a == "--get":
			get = true
		case a == "--url":
			urls = append(urls, next())
		case strings.HasPrefix(a, "--url="):
			urls = append(urls, strings.TrimPrefix(a, "--url="))
		case a == "-d" || a == "-F" || a == "-T" || a == "--json" || a == "--form" || a == "--form-string" || a == "--upload-file" ||
			strings.HasPrefix(a, "--data"):
			body = true
		case strings.HasPrefix(a, "-d") && !strings.HasPrefix(a, "--"), strings.HasPrefix(a, "-F") && !strings.HasPrefix(a, "--"):
			body = true
		case !strings.HasPrefix(a, "-") && (strings.Contains(a, "://") || strings.HasPrefix(a, "$")):
			urls = append(urls, a)
		}
	}
	switch strings.ToUpper(method) {
	case "PUT", "PATCH", "DELETE":
		return true
	case "GET", "HEAD":
		return false
	case "":
		if !body || get {
			return false
		}
	}
	if len(urls) == 0 {
		return true
	}
	for _, u := range urls {
		if !matchAny(c.readPaths, urlPath(u)) {
			return true
		}
	}
	return false
}

// urlPath is the path of a URL as written: after the scheme and host, or
// after a leading variable ("$QUIPU_SERVER/search" gives /search), without
// a query or fragment.
func urlPath(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	}
	if i := strings.IndexByte(u, '/'); i >= 0 {
		u = u[i:]
	} else {
		u = "/"
	}
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	return strings.ToLower(u)
}

// shellCalls parses a shell tool input into the words of each simple
// command. A word with an expansion keeps the expansion as written ($X).
func shellCalls(input json.RawMessage) ([][]string, bool) {
	var in struct {
		Command string `json:"command"`
		Cmd     string `json:"cmd"`
	}
	if len(input) == 0 || json.Unmarshal(input, &in) != nil {
		return nil, false
	}
	command := in.Command
	if command == "" {
		command = in.Cmd
	}
	if command == "" {
		return nil, false
	}
	f, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return nil, false
	}
	var calls [][]string
	syntax.Walk(f, func(node syntax.Node) bool {
		if call, ok := node.(*syntax.CallExpr); ok && len(call.Args) > 0 {
			words := make([]string, len(call.Args))
			for i, w := range call.Args {
				words[i] = wordText(w)
			}
			calls = append(calls, words)
		}
		return true
	})
	return calls, true
}

func wordText(w *syntax.Word) string {
	var b strings.Builder
	var parts func([]syntax.WordPart)
	parts = func(ps []syntax.WordPart) {
		for _, p := range ps {
			switch x := p.(type) {
			case *syntax.Lit:
				b.WriteString(x.Value)
			case *syntax.SglQuoted:
				b.WriteString(x.Value)
			case *syntax.DblQuoted:
				parts(x.Parts)
			case *syntax.ParamExp:
				if x.Param != nil {
					b.WriteString("$" + x.Param.Value)
				} else {
					b.WriteString("$")
				}
			default:
				b.WriteString("$")
			}
		}
	}
	parts(w.Parts)
	return b.String()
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
