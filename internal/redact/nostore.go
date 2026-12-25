package redact

import (
	"path"
	"strings"
)

// DefaultNoStore are the tool-name patterns whose input and response text dp
// does not store unless configuration says otherwise. They name kinds of
// tools that carry a person's private content (mail, calendar, documents and
// drives, browser page text, personal-data graphs), not any one deployment's
// servers. Patterns are case-insensitive globs over the tool name (see
// path.Match); a pattern of the form "source:<name>" matches every call from
// that source.
var DefaultNoStore = []string{
	"mcp__*mail*",
	"mcp__*calendar*",
	"mcp__*gcal*",
	"mcp__*drive*",
	"mcp__*docs*",
	"mcp__*document*",
	"mcp__*playwright*",
	"mcp__*browser*",
	"mcp__*chrome*",
	"*computer_use*",
	"*computer-use*",
	"mcp__*lifegraph*",
}

// NoStore decides which calls are stored without their input and response
// text. The zero value matches nothing.
type NoStore struct {
	patterns []string
}

// NewNoStore builds a rule from the defaults (when useDefaults) followed by
// extra patterns. Blank patterns are ignored.
func NewNoStore(useDefaults bool, extra []string) NoStore {
	var ps []string
	if useDefaults {
		ps = append(ps, DefaultNoStore...)
	}
	for _, p := range extra {
		if p = strings.TrimSpace(p); p != "" {
			ps = append(ps, strings.ToLower(p))
		}
	}
	return NoStore{patterns: ps}
}

// DefaultNoStoreRule is NewNoStore(true, nil).
func DefaultNoStoreRule() NoStore { return NewNoStore(true, nil) }

// Patterns returns the rule's patterns in match order.
func (n NoStore) Patterns() []string { return append([]string(nil), n.patterns...) }

// Match returns the first pattern that matches a call from sourceName to
// toolName, or "" when the call's text may be stored.
func (n NoStore) Match(sourceName, toolName string) string {
	tool := strings.ToLower(toolName)
	src := strings.ToLower(sourceName)
	for _, p := range n.patterns {
		if rest, ok := strings.CutPrefix(p, "source:"); ok {
			if rest == src {
				return p
			}
			continue
		}
		if ok, err := path.Match(p, tool); err == nil && ok {
			return p
		}
	}
	return ""
}
