// Package redact replaces credential-shaped substrings in text that dp is
// about to store. It is a small, fixed pattern set, not a secret scanner with
// entropy heuristics: it targets the shapes that turn up in tool inputs and
// responses (authorization headers, bearer tokens, well-known API key
// prefixes, private key blocks, password= forms) and replaces only the
// secret part, so the surrounding text stays readable.
package redact

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// Marker replaces every redacted value.
const Marker = "<redacted>"

// rule is one pattern. When keep > 0, the first keep capture groups are a
// prefix that is kept (a header name, "password="); everything else in the
// match is replaced.
type rule struct {
	re   *regexp.Regexp
	keep int
}

var rules = []rule{
	// PEM private key blocks, whole.
	{re: regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)},
	// Authorization-style headers and secret-named headers: keep the name.
	{re: regexp.MustCompile(`(?i)((?:authorization|proxy-authorization|cookie|set-cookie|x-[a-z0-9-]*(?:token|key|secret)|api-?key)\s*:\s*)(?:bearer\s+|basic\s+|token\s+)?[^\s'"\\,;]+`), keep: 1},
	// A bare bearer token anywhere in text.
	{re: regexp.MustCompile(`(?i)(\bbearer\s+)[A-Za-z0-9._~+/=-]{8,}`), keep: 1},
	// curl -u / --user credentials.
	{re: regexp.MustCompile(`((?:^|\s)(?:-u|--user)\s*['"]?)[^\s'"\\]+`), keep: 1},
	// Secret query, form and assignment parameters: password=..., token=...
	{re: regexp.MustCompile(`(?i)((?:^|[?&;\s,{"'])(?:access_token|refresh_token|id_token|token|api_key|apikey|client_secret|secret|password|passwd|pwd)["']?\s*[=:]\s*["']?)[^&\s'"\\,;}]+`), keep: 1},
	// Credentials in a URL's userinfo: scheme://user:secret@host
	{re: regexp.MustCompile(`(?i)(\b[a-z][a-z0-9+.-]*://[^\s/:@'"]+:)[^\s/@'"]+(@)`), keep: 2},
	// Well-known API key and token shapes.
	{re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},                                   // AWS access key id
	{re: regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}\b`)},                                  // GitHub tokens
	{re: regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{40,}\b`)},                                // GitHub fine-grained PAT
	{re: regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`)},                                    // GitLab PAT
	{re: regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}\b`)},                               // Slack tokens
	{re: regexp.MustCompile(`\bsk-(?:ant-|proj-|live-|test-)?[A-Za-z0-9_-]{20,}\b`)},            // OpenAI/Anthropic/Stripe-style secret keys
	{re: regexp.MustCompile(`\b[rp]k_(?:live|test)_[A-Za-z0-9]{16,}\b`)},                        // Stripe restricted/publishable live keys
	{re: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},                                       // Google API key
	{re: regexp.MustCompile(`\bya29\.[0-9A-Za-z_-]{20,}`)},                                      // Google OAuth access token
	{re: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)}, // JWT
}

// Text returns s with every credential-shaped substring replaced by Marker,
// and how many replacements were made.
func Text(s string) (string, int) {
	n := 0
	for _, r := range rules {
		if !r.re.MatchString(s) {
			continue
		}
		s = r.re.ReplaceAllStringFunc(s, func(m string) string {
			sub := r.re.FindStringSubmatch(m)
			if sub == nil {
				return m
			}
			var prefix, suffix string
			if r.keep >= 1 && len(sub) > 1 {
				prefix = sub[1]
			}
			if r.keep >= 2 && len(sub) > 2 {
				suffix = sub[2]
			}
			if strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(m, suffix), prefix)) == Marker {
				return m // already redacted
			}
			n++
			return prefix + Marker + suffix
		})
	}
	return s, n
}

// SecretKey reports a JSON object key whose string value is a secret by name.
func SecretKey(k string) bool {
	k = strings.ToLower(k)
	if strings.HasSuffix(k, "_tokens") || strings.HasSuffix(k, "tokens") || strings.Contains(k, "token_count") {
		return false // usage counters, not credentials
	}
	for _, s := range []string{"token", "password", "passwd", "secret", "api_key", "apikey", "authorization", "cookie", "credential", "private_key"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

// Value redacts every string inside a decoded JSON value in place: string
// values under a secret-named key are replaced whole, other strings by Text.
// It returns the (possibly new) value and the number of replacements.
func Value(v any) (any, int) {
	switch x := v.(type) {
	case string:
		return Text(x)
	case []any:
		total := 0
		for i := range x {
			var n int
			x[i], n = Value(x[i])
			total += n
		}
		return x, total
	case map[string]any:
		total := 0
		for k, item := range x {
			if s, ok := item.(string); ok && SecretKey(k) && s != "" && s != Marker {
				x[k] = Marker
				total++
				continue
			}
			var n int
			x[k], n = Value(item)
			total += n
		}
		return x, total
	}
	return v, 0
}

// JSON redacts a raw JSON value. When nothing is redacted the original bytes
// are returned unchanged. When raw is not valid JSON it is returned as is
// with ok=false, so the caller can decide not to store it.
func JSON(raw json.RawMessage) (out json.RawMessage, n int, ok bool) {
	if len(raw) == 0 {
		return raw, 0, true
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return raw, 0, false
	}
	v, n = Value(v)
	if n == 0 {
		return raw, 0, true
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return raw, 0, false
	}
	return json.RawMessage(bytes.TrimRight(buf.Bytes(), "\n")), n, true
}
