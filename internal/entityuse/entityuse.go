// Package entityuse derives which Quipu entities a job READ from the tool
// responses dp already stores. It emits ids, types and counts only: no
// response text, no input, no title ever leaves this package.
//
// Two extractors run over each response: the legend gazetteer (labels of
// governed Quipu classes, the matcher `dp signpost` uses) and a configured
// work-item id pattern. dp only exports rows; the table they land in belongs
// to the consumer.
package entityuse

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/scbrown/desire-path/internal/legend"
	"github.com/scbrown/desire-path/internal/readuse"
)

// Row is one exported (seed, attempt, entity) row.
type Row struct {
	Seed       string `json:"seed"`
	JobID      string `json:"job_id"`
	Attempt    string `json:"attempt"`
	Entity     string `json:"entity"`
	EntityType string `json:"entity_type"`
	How        string `json:"how"`
	Count      int    `json:"count"`
}

// Columns is the TSV header, in Row order.
var Columns = []string{"seed", "job_id", "attempt", "entity", "entity_type", "how", "count"}

// Job is what a session joins to.
type Job struct {
	Seed, JobID, Attempt string
}

// LoadJobs reads job records (one JSON file per job) and maps each recorded
// session id to its job. The field paths come from the classifier's
// JobRecord configuration. The records are only read.
func LoadJobs(dir string, c *readuse.Classifier) (map[string]Job, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	f := c.JobRecord
	out := map[string]Job{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		var rec any
		if dec.Decode(&rec) != nil {
			continue
		}
		job := Job{Seed: first(rec, f.Seed), JobID: first(rec, f.JobID), Attempt: first(rec, f.Attempt)}
		if job.Seed == "" || job.JobID == "" {
			continue
		}
		for _, v := range lookup(rec, f.Sessions) {
			if id := scalar(v); id != "" {
				out[id] = job
			}
		}
	}
	return out, nil
}

// lookup returns the values at a dotted path; a segment ending in [] iterates
// an array.
func lookup(v any, path string) []any {
	if path == "" {
		return []any{v}
	}
	seg, rest, _ := strings.Cut(path, ".")
	iter := strings.HasSuffix(seg, "[]")
	if seg = strings.TrimSuffix(seg, "[]"); seg != "" {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		if v, ok = m[seg]; !ok {
			return nil
		}
	}
	if !iter {
		return lookup(v, rest)
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []any
	for _, e := range arr {
		out = append(out, lookup(e, rest)...)
	}
	return out
}

func first(v any, path string) string {
	for _, x := range lookup(v, path) {
		if s := scalar(x); s != "" {
			return s
		}
	}
	return ""
}

func scalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return ""
}

// JobFromMetadata is the join for rows recorded with job attribution
// (job_agent, job_task). The seed is the task without its configured prefix.
// A row without both, or whose task is only a prefix, has no recorded job.
func JobFromMetadata(meta map[string]json.RawMessage, c *readuse.Classifier) (Job, bool) {
	agent := strings.TrimSpace(str(meta["job_agent"]))
	task := strings.TrimSpace(str(meta["job_task"]))
	if agent == "" || task == "" {
		return Job{}, false
	}
	seed := strings.TrimSpace(c.Seed(task))
	if seed == "" {
		return Job{}, false
	}
	return Job{Seed: seed, JobID: agent}, true
}

func str(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// IsRead reports whether a stored call is a Quipu read, by the same
// classifier ingest used to keep its input.
func IsRead(c *readuse.Classifier, toolName string, meta map[string]json.RawMessage) bool {
	var argv0 []string
	_ = json.Unmarshal(meta["command_argv0"], &argv0)
	return c.IsRead(toolName, argv0, meta["tool_input"])
}

// maxText bounds the text read from one response.
const maxText = 4 << 20

// ResponseText extracts the text of a stored tool_response: a plain string,
// a shell result (stdout, stderr, output), an MCP content-block array, or a
// nested text field.
func ResponseText(raw json.RawMessage) string {
	var b strings.Builder
	appendText(&b, raw, 0)
	return b.String()
}

func appendText(b *strings.Builder, raw json.RawMessage, depth int) {
	if len(raw) == 0 || depth > 6 || b.Len() >= maxText {
		return
	}
	switch raw[0] {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(s)
		}
	case '[':
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) == nil {
			for _, item := range items {
				appendText(b, item, depth+1)
			}
		}
	case '{':
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil {
			return
		}
		for _, key := range []string{"stdout", "stderr", "output", "text", "content", "result", "file"} {
			appendText(b, m[key], depth+1)
		}
	}
}

func idByte(b byte) bool {
	return b == '_' || b == '-' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// ItemIDs returns the work-item ids a text names with the configured
// pattern, in text order and with repeats. A match must not follow
// [\w/.-] or precede [\w-]; Go's regexp has no lookaround, so the rule is
// checked by hand. A nil pattern finds nothing.
func ItemIDs(re *regexp.Regexp, text string) []string {
	if re == nil {
		return nil
	}
	var out []string
	for _, loc := range re.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if start > 0 {
			if p := text[start-1]; idByte(p) || p == '/' || p == '.' {
				continue
			}
		}
		// A backtracking engine drops trailing ".N" parts until the next byte
		// is allowed; do the same.
		for end < len(text) && idByte(text[end]) {
			dot := strings.LastIndexByte(text[start:end], '.')
			if dot < 0 {
				end = -1
				break
			}
			end = start + dot
		}
		if end > start {
			out = append(out, text[start:end])
		}
	}
	return out
}

// Entity is one (entity, type) a response names.
type Entity struct{ ID, Type string }

// Extract returns the distinct entities one response text names: gazetteer
// entities by IRI with their class, and work items as item:<id>.
func Extract(g *legend.Gazetteer, items *regexp.Regexp, text string) []Entity {
	seen := map[Entity]bool{}
	var out []Entity
	add := func(e Entity) {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	for _, m := range g.Match(text) {
		for _, e := range m.IRIs {
			add(Entity{ID: e.IRI, Type: e.Type})
		}
	}
	for _, id := range ItemIDs(items, text) {
		add(Entity{ID: "item:" + id, Type: "item"})
	}
	return out
}

// Counter accumulates rows: count is the number of read calls of the job
// whose response named the entity.
type Counter struct {
	rows map[[5]string]int
}

// NewCounter returns an empty counter.
func NewCounter() *Counter { return &Counter{rows: map[[5]string]int{}} }

// Add counts one call's entities for a job.
func (c *Counter) Add(job Job, entities []Entity) {
	for _, e := range entities {
		c.rows[[5]string{job.Seed, job.JobID, job.Attempt, e.ID, e.Type}]++
	}
}

// Rows returns the rows sorted by seed, job, attempt, entity and type.
func (c *Counter) Rows() []Row {
	out := make([]Row, 0, len(c.rows))
	for k, n := range c.rows {
		out = append(out, Row{Seed: k[0], JobID: k[1], Attempt: k[2], Entity: k[3], EntityType: k[4], How: "read", Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Seed != b.Seed {
			return a.Seed < b.Seed
		}
		if a.JobID != b.JobID {
			return a.JobID < b.JobID
		}
		if a.Attempt != b.Attempt {
			return a.Attempt < b.Attempt
		}
		if a.Entity != b.Entity {
			return a.Entity < b.Entity
		}
		return a.EntityType < b.EntityType
	})
	return out
}
