package analyze

import (
	"embed"
	"encoding/json"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/scbrown/desire-path/internal/model"
	"mvdan.cc/sh/v3/syntax"
)

//go:embed data/command_idioms.json
var idiomData embed.FS

type commandSpec struct {
	Command  []string          `json:"command"`
	Flags    map[string]string `json:"flags"`
	Literals []string          `json:"literals"`
	Rules    []idiomRule       `json:"rules"`
}
type idiomRule struct {
	ID       string `json:"id"`
	Trailing string `json:"trailing"`
	Flag     string `json:"flag"`
	Value    string `json:"value"`
	Relative bool   `json:"relative"`
}

var commandSpecs = func() []commandSpec {
	data, err := idiomData.ReadFile("data/command_idioms.json")
	if err != nil {
		panic(err)
	}
	var specs []commandSpec
	if err := json.Unmarshal(data, &specs); err != nil {
		panic(err)
	}
	return specs
}()

// ArgumentObservation names a data-declared idiom expectation, not a proven failure.
type ArgumentObservation struct {
	Rule  string `json:"rule"`
	Shape string `json:"shape"`
}

// ArgumentShapes parses submitted shell calls without executing them. Values are
// replaced; only data-declared command words, flags and idiom literals survive.
// Unsupported wrappers or dynamic command identities make the inventory unknown.
func ArgumentShapes(raw json.RawMessage) ([]string, []ArgumentObservation, bool) {
	if len(raw) > 64*1024 {
		return nil, nil, false
	}
	var input struct {
		Command string `json:"command"`
		Cmd     string `json:"cmd"`
	}
	if json.Unmarshal(raw, &input) != nil {
		return nil, nil, false
	}
	command := input.Command
	if command == "" {
		command = input.Cmd
	}
	if command == "" {
		return nil, nil, false
	}
	f, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return nil, nil, false
	}
	shapes := []string{}
	observations := []ArgumentObservation{}
	known := true
	syntax.Walk(f, func(node syntax.Node) bool {
		call, ok := node.(*syntax.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		name, plain := literal(call.Args[0])
		name = path.Base(name)
		if !plain || !familyName.MatchString(name) {
			known = false
			return false
		}
		switch name {
		case "env", "timeout", "sudo", "sh", "bash", "eval", "exec", "xargs":
			known = false
			return false
		}
		if len(shapes) >= 64 {
			known = false
			return false
		}
		args := make([]string, len(call.Args))
		args[0] = name
		for i := 1; i < len(args); i++ {
			args[i], _ = argumentLiteral(call.Args[i].Parts)
		}
		spec := commandSpec{Command: []string{name}}
		for _, candidate := range commandSpecs {
			if len(args) < len(candidate.Command) {
				continue
			}
			match := true
			for i, w := range candidate.Command {
				if args[i] != w {
					match = false
					break
				}
			}
			if match {
				spec = candidate
				break
			}
		}
		tokens := append([]string{}, spec.Command...)
		flags := map[string]string{}
		for i := len(spec.Command); i < len(args); i++ {
			arg := args[i]
			flag, value, equals := strings.Cut(arg, "=")
			if placeholder, ok := spec.Flags[flag]; ok {
				if !equals && i+1 < len(args) {
					i++
					value = args[i]
				}
				flags[flag] = value
				tokens = append(tokens, flag)
				retained := placeholder
				if value == "-" {
					retained = "-"
				}
				for _, v := range spec.Literals {
					if value == v {
						retained = v
					}
				}
				tokens = append(tokens, retained)
			} else if arg == "-" {
				tokens = append(tokens, "-")
			} else {
				tokens = append(tokens, "<arg>")
			}
		}
		shape := strings.Join(tokens, " ")
		shapes = append(shapes, shape)
		for _, rule := range spec.Rules {
			match := rule.Trailing != "" && len(args) > len(spec.Command) && args[len(args)-1] == rule.Trailing
			if rule.Flag != "" {
				value, exists := flags[rule.Flag]
				match = exists && value == rule.Value
				if rule.Relative {
					match = exists && relativeIdiom(value)
				}
			}
			if match {
				observations = append(observations, ArgumentObservation{rule.ID, shape})
			}
		}
		return true
	})
	if !known || len(shapes) == 0 {
		return nil, nil, false
	}
	return shapes, observations, true
}

// argumentLiteral accepts static quoting but refuses expansion, substitution and
// concatenations containing dynamic values. Command identities stay stricter.
func argumentLiteral(parts []syntax.WordPart) (string, bool) {
	var out strings.Builder
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.Lit:
			out.WriteString(p.Value)
		case *syntax.SglQuoted:
			out.WriteString(p.Value)
		case *syntax.DblQuoted:
			value, ok := argumentLiteral(p.Parts)
			if !ok {
				return "", false
			}
			out.WriteString(value)
		default:
			return "", false
		}
	}
	return out.String(), true
}

func relativeIdiom(value string) bool {
	if len(value) < 2 {
		return false
	}
	for _, c := range value[:len(value)-1] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return strings.ContainsRune("dhms", rune(value[len(value)-1]))
}

// CommandShape summarizes one argument pattern without retaining argument values.
type CommandShape struct {
	Shape         string    `json:"shape"`
	Count         int       `json:"count"`
	Agents        int       `json:"distinct_agents"`
	MissingAgents int       `json:"missing_agents"`
	LastSeen      time.Time `json:"last_seen"`
}

// ShapeReport discloses normalization coverage alongside ranked command shapes.
type ShapeReport struct {
	Shapes   []CommandShape `json:"shapes"`
	Unknown  int            `json:"unknown"`
	Excluded int            `json:"excluded"`
}

// AggregateCommandShapes counts each submitted shape once per desire. Declared
// agent metadata supplies attribution; session IDs never stand in for agents.
func AggregateCommandShapes(desires []model.Desire) ShapeReport {
	report := ShapeReport{Shapes: []CommandShape{}}
	groups := map[string]*CommandShape{}
	agents := map[string]map[string]bool{}
	for _, d := range desires {
		if d.Category == model.CategoryTurnPattern || d.Source == "quipu-review" {
			report.Excluded++
			continue
		}
		switch d.ToolName {
		case "Bash", "exec_command", "functions.exec_command":
		default:
			report.Unknown++
			continue
		}
		shapes, _, ok := ArgumentShapes(d.ToolInput)
		if !ok {
			report.Unknown++
			continue
		}
		var metadata map[string]json.RawMessage
		// Malformed or absent metadata leaves attribution unknown.
		_ = json.Unmarshal(d.Metadata, &metadata)
		var agent string
		_ = json.Unmarshal(metadata["agent"], &agent)
		seen := map[string]bool{}
		for _, shape := range shapes {
			if seen[shape] {
				continue
			}
			seen[shape] = true
			if groups[shape] == nil {
				groups[shape] = &CommandShape{Shape: shape}
				agents[shape] = map[string]bool{}
			}
			g := groups[shape]
			g.Count++
			if d.Timestamp.After(g.LastSeen) {
				g.LastSeen = d.Timestamp
			}
			if strings.TrimSpace(agent) == "" {
				g.MissingAgents++
			} else {
				agents[shape][agent] = true
			}
		}
	}
	for shape, g := range groups {
		g.Agents = len(agents[shape])
		report.Shapes = append(report.Shapes, *g)
	}
	sort.Slice(report.Shapes, func(i, j int) bool {
		a, b := report.Shapes[i], report.Shapes[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.Agents != b.Agents {
			return a.Agents > b.Agents
		}
		if !a.LastSeen.Equal(b.LastSeen) {
			return a.LastSeen.After(b.LastSeen)
		}
		return a.Shape < b.Shape
	})
	return report
}
