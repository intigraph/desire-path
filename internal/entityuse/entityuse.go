// Package entityuse derives which Quipu entities a job READ from the tool
// responses dp already stores. It emits ids, types and counts only: no
// response text, no input, no title ever leaves this package.
//
// Two extractors run over each response: the legend gazetteer (labels of
// governed Quipu classes, the matcher `dp signpost` uses) and the work-item
// id rule of the transcript-side entity_use table, so both sources name
// items the same way.
package entityuse

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/scbrown/desire-path/internal/legend"
)

// Row is one exported (seed, attempt, entity) row. Column names follow the
// transcript-side entity_use table so the two can be unioned.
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

// LoadJobs reads job records (one JSON file per job, as the job controller
// writes them) and maps each recorded session id to its job.
func LoadJobs(dir string) (map[string]Job, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	out := map[string]Job{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var rec struct {
			Name    string          `json:"name"`
			Item    string          `json:"item"`
			Attempt json.RawMessage `json:"attempt"`
			Usage   struct {
				Sessions []struct {
					ID string `json:"id"`
				} `json:"sessions"`
			} `json:"usage"`
		}
		if json.Unmarshal(b, &rec) != nil || rec.Item == "" {
			continue
		}
		job := Job{Seed: rec.Item, JobID: rec.Name, Attempt: rawScalar(rec.Attempt)}
		for _, s := range rec.Usage.Sessions {
			if s.ID != "" {
				out[s.ID] = job
			}
		}
	}
	return out, nil
}

func rawScalar(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// JobFromMetadata is the join for rows recorded with job attribution
// (shanty_agent, shanty_task). The task is the job kind followed by the item.
func JobFromMetadata(meta map[string]json.RawMessage) (Job, bool) {
	agent, task := str(meta["shanty_agent"]), str(meta["shanty_task"])
	if task == "" {
		return Job{}, false
	}
	seed := task
	for _, kind := range []string{"eph-task-", "eph-review-"} {
		if strings.HasPrefix(seed, kind) {
			seed = strings.TrimPrefix(seed, kind)
			break
		}
	}
	return Job{Seed: seed, JobID: agent}, true
}

func str(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// quipuWrites are name fragments of Quipu MCP tools that change the graph or
// its configuration. A call to one of them is not a read.
var quipuWrites = []string{
	"import", "knot", "retract", "_set", "update", "apply", "decide", "commit",
	"promote", "create", "write", "accept", "reject", "freeze", "thaw", "label",
	"load_ontology", "propose", "backfill", "episode", "stage", "share", "store",
	"align", "merge", "mapping",
}

// IsQuipuRead reports whether a stored call is a Quipu read: a non-writing
// Quipu MCP tool, or a shell call whose parsed programs include sd,
// st-context, cy or curl.
func IsQuipuRead(toolName string, meta map[string]json.RawMessage) bool {
	lower := strings.ToLower(toolName)
	if strings.HasPrefix(lower, "mcp") && strings.Contains(lower, "quipu") {
		for _, w := range quipuWrites {
			if strings.Contains(lower, w) {
				return false
			}
		}
		return true
	}
	var argv0 []string
	_ = json.Unmarshal(meta["command_argv0"], &argv0)
	for _, name := range argv0 {
		switch name {
		case "sd", "st-context", "cy", "curl":
			return true
		}
	}
	return false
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

// itemID is the candidate form of a work-item id. The surrounding-character
// rule (not after [\w/.-], not before [\w-]) is checked by hand because Go's
// regexp has no lookaround.
var itemID = regexp.MustCompile(`aegis-[a-z0-9]{2,6}(?:\.[0-9]+)*`)

func idByte(b byte) bool {
	return b == '_' || b == '-' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// ItemIDs returns the work-item ids a text names, with the transcript-side
// rule (?<![\w/.-])(aegis-[a-z0-9]{2,6}(?:\.\d+)*)(?![\w-]), in text order
// and with repeats.
func ItemIDs(text string) []string {
	var out []string
	for _, loc := range itemID.FindAllStringIndex(text, -1) {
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
func Extract(g *legend.Gazetteer, text string) []Entity {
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
	for _, id := range ItemIDs(text) {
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

// Rows returns the rows sorted by seed, job, entity.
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
		return a.Entity < b.Entity
	})
	return out
}
