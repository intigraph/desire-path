package readuse

import "strings"

// filterSpec is the closed flag list of one pure output filter: a program
// that reads only its standard input and writes only its standard output.
// Any flag not listed (an output file, a file of patterns or programs, a
// recursive search, a follow) makes the call not a filter.
type filterSpec struct {
	shortBool  string          // short flags without a value
	shortValue string          // short flags with a value, inline or next
	longBool   map[string]bool // long flags without a value
	longValue  map[string]bool // long flags with one value
	longPair   map[string]bool // long flags with two values (jq --arg name v)
	numeric    bool            // -N is a count (head -5)
	// minPos and maxPos bound the positional operands, none of which is a
	// file: a jq program, a grep pattern, tr's sets.
	minPos, maxPos int
	// patternFlag, when set, is the short flag that gives a grep pattern; with
	// it the pattern operand is not needed.
	patternFlag byte
	// longPattern is the long form of patternFlag.
	longPattern string
}

var grepSpec = filterSpec{
	shortBool:   "EFGPiyvwxcLloqsbHhnTZz",
	shortValue:  "eABCm",
	longBool:    set("extended-regexp", "fixed-strings", "basic-regexp", "perl-regexp", "ignore-case", "no-ignore-case", "invert-match", "word-regexp", "line-regexp", "count", "only-matching", "quiet", "silent", "no-messages", "byte-offset", "with-filename", "no-filename", "line-number", "initial-tab", "null", "null-data", "files-with-matches", "files-without-match", "color", "colour", "text"),
	longValue:   set("regexp", "after-context", "before-context", "context", "max-count", "label"),
	minPos:      1,
	maxPos:      1,
	patternFlag: 'e',
	longPattern: "regexp",
}

// filters is the closed allowlist of pure output filters. less and more are
// absent: they are interactive.
var filters = map[string]filterSpec{
	"head": {
		shortBool: "qvz", shortValue: "nc", numeric: true,
		longBool:  set("quiet", "silent", "verbose", "zero-terminated"),
		longValue: set("lines", "bytes"),
	},
	"tail": {
		shortBool: "qvz", shortValue: "nc", numeric: true,
		longBool:  set("quiet", "silent", "verbose", "zero-terminated"),
		longValue: set("lines", "bytes"),
	},
	"jq": {
		shortBool: "rjacnesSCMR",
		longBool: set("raw-output", "raw-output0", "join-output", "ascii-output", "compact-output", "null-input",
			"exit-status", "slurp", "sort-keys", "color-output", "monochrome-output", "raw-input", "tab", "seq", "stream"),
		longValue: set("indent"),
		longPair:  set("arg", "argjson"),
		minPos:    1, maxPos: 1,
	},
	"wc": {
		shortBool: "clmwL",
		longBool:  set("bytes", "chars", "lines", "words", "max-line-length"),
	},
	"sort": {
		shortBool:  "bdfghiMnRrsuVz",
		shortValue: "kt",
		longBool: set("ignore-leading-blanks", "dictionary-order", "ignore-case", "general-numeric-sort",
			"human-numeric-sort", "ignore-nonprinting", "month-sort", "numeric-sort", "random-sort", "reverse",
			"stable", "unique", "version-sort", "zero-terminated"),
		longValue: set("key", "field-separator"),
	},
	"uniq": {
		shortBool: "cdDiuz", shortValue: "fsw",
		longBool:  set("count", "repeated", "all-repeated", "ignore-case", "unique", "zero-terminated"),
		longValue: set("skip-fields", "skip-chars", "check-chars"),
	},
	"cut": {
		shortBool: "nsz", shortValue: "bcdf",
		longBool:  set("only-delimited", "complement", "zero-terminated"),
		longValue: set("bytes", "characters", "delimiter", "fields", "output-delimiter"),
	},
	"tr": {
		shortBool: "cCdst",
		longBool:  set("complement", "delete", "squeeze-repeats", "truncate-set1"),
		minPos:    1, maxPos: 2,
	},
	"grep":  grepSpec,
	"egrep": grepSpec,
	"rg": {
		shortBool:  "iSsvwxcloqnNFUHI",
		shortValue: "eABCmt",
		longBool: set("ignore-case", "smart-case", "case-sensitive", "invert-match", "word-regexp", "line-regexp",
			"count", "only-matching", "quiet", "line-number", "no-line-number", "fixed-strings", "with-filename",
			"no-filename", "no-heading", "heading", "json", "color"),
		longValue:   set("regexp", "after-context", "before-context", "context", "max-count", "replace"),
		minPos:      1,
		maxPos:      1,
		patternFlag: 'e',
		longPattern: "regexp",
	},
	"column": {
		shortBool: "txnJ", shortValue: "scoN",
		longBool:  set("table", "fillrows", "json"),
		longValue: set("separator", "output-separator", "table-columns", "output-width"),
	},
}

// pureFilter reports whether a pipeline stage is a pure output filter: a bare
// name in filters and only that filter's flags, with no file operand.
func pureFilter(words []string) bool {
	spec, ok := filters[words[0]]
	if !ok {
		return false
	}
	args := words[1:]
	pos, pattern := 0, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() bool {
			i++
			return i < len(args)
		}
		switch {
		case a == "--":
			pos += len(args) - i - 1
			i = len(args)
		case a == "-" || !strings.HasPrefix(a, "-"):
			pos++
		case strings.HasPrefix(a, "--"):
			name, _, inline := strings.Cut(a[2:], "=")
			switch {
			case spec.longValue[name]:
				if !inline && !next() {
					return false
				}
				if name == spec.longPattern && spec.longPattern != "" {
					pattern = true
				}
			case spec.longPair[name] && !inline:
				if !next() || !next() {
					return false
				}
			case spec.longBool[name]:
				// --color=never and the like are allowed: they change only
				// how the output looks.
				if inline && name != "color" && name != "colour" {
					return false
				}
			default:
				return false
			}
		case spec.numeric && isDigits(a[1:]):
		default:
			for j := 1; j < len(a); j++ {
				f := a[j]
				switch {
				case strings.IndexByte(spec.shortValue, f) >= 0:
					if j == len(a)-1 && !next() {
						return false
					}
					if f == spec.patternFlag && spec.patternFlag != 0 {
						pattern = true
					}
					j = len(a)
				case strings.IndexByte(spec.shortBool, f) >= 0:
				default:
					return false
				}
			}
		}
	}
	min, max := spec.minPos, spec.maxPos
	if pattern {
		min, max = 0, 0
	}
	return pos >= min && pos <= max
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
