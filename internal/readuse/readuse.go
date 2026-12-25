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
	readCmds     [][]string
	curl         bool
	flags        map[string]map[string]bool
	valueFlags   map[string]map[string]bool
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
	for _, rc := range cfg.ReadCommands {
		words := strings.Fields(rc)
		if len(words) == 0 {
			continue
		}
		switch {
		case words[0] == "curl" && len(words) == 1:
			c.curl = true
		case len(words) == 1:
			return nil, fmt.Errorf("entity_use.read_commands: %q names no subcommand", rc)
		case words[0] == "curl":
			return nil, fmt.Errorf("entity_use.read_commands: %q: curl takes no subcommand", rc)
		}
		if !c.isProgram(words[0]) {
			c.programs = append(c.programs, words[0])
		}
		c.readCmds = append(c.readCmds, words)
	}
	c.flags = flagSets(cfg.Flags)
	c.valueFlags = flagSets(cfg.ValueFlags)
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

func flagSets(in map[string][]string) map[string]map[string]bool {
	out := make(map[string]map[string]bool, len(in))
	for prog, names := range in {
		out[prog] = set(names...)
	}
	return out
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
// pattern and no write pattern, or a shell call that positively matches the
// closed read allowlist. Every other call is not a read: its input is never
// kept and its response never counted.
//
// A shell call is a read when its parsed programs (command_argv0) include a
// read program, its command, read from input (the tool_input, with a
// "command" or "cmd" field), parses, contains no indirect part, and every
// call in it is a read call of a read program, or a pure output filter in a
// later stage of a pipeline (tool show x | jq .y | head). Any other call
// beside a read (git log && tool show x, tool show x | tee f, bash script.sh,
// eval, sh -c) makes the whole command not a read, and so does an indirect
// part: a heredoc or here-string, a command or process substitution, a
// function, a declaration (export, local), a test or arithmetic command, or
// time.
//
//   - a pure output filter is a call, after the first stage of a | pipeline,
//     of head, tail, jq, wc, sort, uniq, cut, tr, grep, egrep, rg or column,
//     named bare (no path), with no redirect, no assignment and no file
//     operand, whose every flag is in that filter's list (see filters). So
//     jq --rawfile, jq -f, sort -o, grep -r, grep -f and tail -f are not
//     filters, and neither is a filter in the first stage or after && or ;.
//
//   - a program's call is a read when its leading words, after its flags and
//     their values are skipped, match a read_commands entry ("tool show"
//     matches tool --db x show y). Every flag must be listed for the program
//     in flags or value_flags; an unknown flag, whose value could shift the
//     subcommand, makes the call not a read;
//
//   - a curl call is a read when "curl" is a read_commands entry and every
//     flag in it is known to dp, it uploads nothing (-T, --upload-file), and
//     either it sends GET or HEAD (-X/--request GET or HEAD, -I, -G, or no
//     method and no body) with no body flag at all, or it sends POST (set
//     with -X/--request or implied by a body: -d, --data*, --json, -F,
//     --form*) to URLs whose paths all match read_paths. A body flag on a GET
//     or HEAD, -G -d included, makes the call not a read. With no read_paths,
//     no POST is a read. Combined short flags (-sX DELETE, -sXPOST, -sd x)
//     are parsed.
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
	for _, call := range calls {
		words := call.words
		if len(words) == 0 {
			continue
		}
		if call.filter && pureFilter(words) {
			continue
		}
		if !c.isProgram(path.Base(words[0])) || !c.isReadCall(words) {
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

// isReadCall applies the allowlist to one call of a read program.
func (c *Classifier) isReadCall(words []string) bool {
	prog := path.Base(words[0])
	if prog == "curl" && c.curl {
		return c.curlRead(words[1:])
	}
	pos, ok := c.positionals(prog, words[1:])
	if !ok {
		return false
	}
	for _, rc := range c.readCmds {
		if rc[0] != prog || len(rc) < 2 || len(pos) < len(rc)-1 {
			continue
		}
		match := true
		for i, w := range rc[1:] {
			if pos[i] != w {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// positionals returns a program's arguments with its flags and their values
// skipped, or false when a flag is not listed for the program.
func (c *Classifier) positionals(prog string, args []string) ([]string, bool) {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(pos, args[i+1:]...), true
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		name, _, inline := strings.Cut(a, "=")
		switch {
		case c.valueFlags[prog][name]:
			if !inline {
				i++
				if i >= len(args) {
					return nil, false
				}
			}
		case c.flags[prog][name] && !inline:
		default:
			return nil, false
		}
	}
	return pos, true
}

// curl's own options. These describe curl, not any deployment.
var (
	// Short options that take a value, and short options that do not. -K
	// (a config file), -Q (FTP commands) and -: (a next request) are absent,
	// so a call using one is not a read.
	curlShortValue = "AbcCdDeEFHhmoPrtTuUwxXyYz"
	curlShortBool  = "#0123456aBfgGiIjJkLlMnNOpqRsSvVZ"
	curlLongValue  = set("abstract-unix-socket", "aws-sigv4", "cacert", "capath", "cert", "cert-type", "ciphers",
		"connect-timeout", "connect-to", "cookie", "cookie-jar", "data", "data-ascii", "data-binary", "data-raw",
		"data-urlencode", "dns-servers", "dump-header", "expect100-timeout", "form", "form-string", "header",
		"interface", "json", "keepalive-time", "key", "key-type", "limit-rate", "max-filesize", "max-redirs",
		"max-time", "netrc-file", "noproxy", "oauth2-bearer", "output", "pass", "proxy", "proxy-header",
		"proxy-user", "range", "referer", "request", "resolve", "retry", "retry-delay", "retry-max-time",
		"stderr", "time-cond", "trace", "trace-ascii", "unix-socket", "upload-file", "url", "user",
		"user-agent", "write-out")
	curlLongBool = set("anyauth", "basic", "compressed", "create-dirs", "digest", "fail", "fail-early",
		"fail-with-body", "get", "globoff", "head", "http1.0", "http1.1", "http2", "http2-prior-knowledge",
		"http3", "include", "insecure", "ipv4", "ipv6", "location", "location-trusted", "negotiate", "netrc",
		"netrc-optional", "no-buffer", "no-keepalive", "no-progress-meter", "ntlm", "path-as-is",
		"progress-bar", "raw", "remote-header-name", "remote-name", "remote-time", "show-error", "silent",
		"ssl", "styled-output", "tcp-nodelay", "tlsv1.2", "tlsv1.3", "verbose")
)

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// curlRead reports whether a curl call is a read under the curl rule.
func (c *Classifier) curlRead(args []string) bool {
	var (
		method             string
		head, get          bool
		data, body, upload bool
		urls               []string
	)
	option := func(name, value string) {
		switch name {
		case "X", "request":
			method = strings.ToUpper(value)
		case "I", "head":
			head = true
		case "G", "get":
			get = true
		case "d", "data", "data-ascii", "data-binary", "data-raw", "data-urlencode":
			data = true
		case "F", "form", "form-string", "json":
			body = true
		case "T", "upload-file":
			upload = true
		case "url":
			urls = append(urls, value)
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() (string, bool) {
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		switch {
		case a == "--":
			urls = append(urls, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(a, "--"):
			name, value, inline := strings.Cut(a[2:], "=")
			switch {
			case curlLongValue[name]:
				if !inline {
					v, ok := next()
					if !ok {
						return false
					}
					value = v
				}
				option(name, value)
			case curlLongBool[name] && !inline:
				option(name, "")
			default:
				return false
			}
		case strings.HasPrefix(a, "-") && len(a) > 1:
			// A cluster of short options: each letter is a flag until one
			// that takes a value, which takes the rest of the word or the
			// next word.
			for j := 1; j < len(a); j++ {
				f := a[j]
				switch {
				case strings.IndexByte(curlShortValue, f) >= 0:
					value := a[j+1:]
					if value == "" {
						v, ok := next()
						if !ok {
							return false
						}
						value = v
					}
					option(string(f), value)
					j = len(a)
				case strings.IndexByte(curlShortBool, f) >= 0:
					option(string(f), "")
				default:
					return false
				}
			}
		default:
			urls = append(urls, a)
		}
	}
	if upload || len(urls) == 0 {
		return false
	}
	hasBody := data || body
	if method == "" {
		switch {
		case head:
			method = "HEAD"
		case get:
			method = "GET"
		case hasBody:
			method = "POST"
		default:
			method = "GET"
		}
	}
	switch method {
	case "GET", "HEAD":
		// Any body flag on a GET or HEAD (-X GET -d x, -G -d x, -I -d x)
		// is not a read.
		return !hasBody
	case "POST":
		if head || get {
			return false
		}
	default:
		return false
	}
	if len(c.readPaths) == 0 {
		return false
	}
	for _, u := range urls {
		if !matchAny(c.readPaths, urlPath(u)) {
			return false
		}
	}
	return true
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

// shellCall is one simple command: its words, and whether it may be a pure
// output filter: a bare call in a later stage of a | pipeline, with no
// redirect, assignment, negation or background.
type shellCall struct {
	words  []string
	filter bool
}

// shellCalls parses a shell tool input into the words of each simple
// command. A word with an expansion keeps the expansion as written ($X). It
// returns false when the command does not parse or has an indirect part,
// whose effect dp cannot see from the words of its calls.
func shellCalls(input json.RawMessage) ([]shellCall, bool) {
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
	var calls []shellCall
	laterStage := map[*syntax.Stmt]bool{}
	filterCall := map[*syntax.CallExpr]bool{}
	indirect := false
	syntax.Walk(f, func(node syntax.Node) bool {
		switch x := node.(type) {
		case *syntax.BinaryCmd:
			if x.Op == syntax.Pipe {
				for _, s := range pipeStages(x)[1:] {
					laterStage[s] = true
				}
			}
		case *syntax.Stmt:
			if call, ok := x.Cmd.(*syntax.CallExpr); ok && laterStage[x] &&
				len(x.Redirs) == 0 && !x.Negated && !x.Background && !x.Coprocess && len(call.Assigns) == 0 {
				filterCall[call] = true
			}
		case *syntax.CallExpr:
			if len(x.Args) > 0 {
				words := make([]string, len(x.Args))
				for i, w := range x.Args {
					words[i] = wordText(w)
				}
				calls = append(calls, shellCall{words: words, filter: filterCall[x] && plainWords(x.Args)})
			}
		case *syntax.Redirect:
			if x.Op == syntax.Hdoc || x.Op == syntax.DashHdoc || x.Op == syntax.WordHdoc {
				indirect = true
			}
		case *syntax.CmdSubst, *syntax.ProcSubst, *syntax.FuncDecl, *syntax.DeclClause,
			*syntax.LetClause, *syntax.CoprocClause, *syntax.TestClause, *syntax.ArithmCmd,
			*syntax.TimeClause, *syntax.TestDecl:
			indirect = true
		}
		return !indirect
	})
	if indirect {
		return nil, false
	}
	return calls, true
}

// pipeStages returns the stages of a | pipeline in order. A |& stage ends
// the flattening: it is a stage of its own, never a filter.
func pipeStages(b *syntax.BinaryCmd) []*syntax.Stmt {
	var out []*syntax.Stmt
	var side func(s *syntax.Stmt)
	side = func(s *syntax.Stmt) {
		if inner, ok := s.Cmd.(*syntax.BinaryCmd); ok && inner.Op == syntax.Pipe &&
			len(s.Redirs) == 0 && !s.Negated && !s.Background {
			side(inner.X)
			side(inner.Y)
			return
		}
		out = append(out, s)
	}
	side(b.X)
	side(b.Y)
	return out
}

// plainWords reports whether every word is one word after expansion and
// names no file by a pattern: each part is quoted, or a literal with no
// glob or brace character. An unquoted $X could split into flags or file
// operands (grep $X with X="-r ."), and an unquoted * names files.
func plainWords(words []*syntax.Word) bool {
	for _, w := range words {
		for _, p := range w.Parts {
			switch x := p.(type) {
			case *syntax.Lit:
				if strings.ContainsAny(x.Value, "*?[{~") {
					return false
				}
			case *syntax.SglQuoted, *syntax.DblQuoted:
			default:
				return false
			}
		}
	}
	return true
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

// Programs returns the programs named in read_commands, for a store
// prefilter.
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
