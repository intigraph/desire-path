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
	// A JSON string member with a secret-named key written inside a string,
	// such as the body of curl -d '{"token":"..."}', escaped quotes included.
	// The whole value is replaced, spaces and all ("Bearer x").
	{re: regexp.MustCompile(`(?i)(\\?"[a-z0-9_-]*(?:token|password|passwd|secret|authorization|cookie|credential|api_?key|private_?key|access_?key|secret_?key)\\?"\s*:\s*\\?")(?:[^"\\]|\\[^"])+`), keep: 1},
	// Cookie and Set-Cookie headers: keep the name, replace the whole value
	// (every name=value pair and attribute up to the end of the line or the
	// closing quote), not only the first pair.
	{re: regexp.MustCompile(`(?i)(\b(?:set-)?cookie\s*:\s*)[^\r\n'"\\]+`), keep: 1},
	// Authorization-style headers, a bare Token header and secret-named
	// headers: keep the name. An Authorization value's scheme (Bearer, Basic,
	// Token) goes with the secret.
	{re: regexp.MustCompile(`(?i)((?:authorization|proxy-authorization|private-token|(?:\b|-H)token|[a-z0-9-]*-(?:token|key|secret)|x-[a-z0-9-]*(?:token|key|secret)|api-?key)\s*:\s*)(?:bearer\s+|basic\s+|token\s+)?[^\s'"\\,;]+`), keep: 1},
	// A bare bearer token anywhere in text.
	{re: regexp.MustCompile(`(?i)(\bbearer\s+)[A-Za-z0-9._~+/=-]{8,}`), keep: 1},
	// -u / --user followed by a user:password value, whatever the program.
	// Other -u flags (git push -u, sort -u, python -u, ps -u name) carry no
	// colon and are left alone; curl's own flags are handled by curlFlags.
	{re: regexp.MustCompile(`((?:^|\s)(?:-u|--user)(?:\s+|=)?['"]?)[^\s'"\\:-][^\s'"\\:]*:[^\s'"\\]+`), keep: 1},
	// Secret query, form and assignment parameters: password=..., token=...
	{re: regexp.MustCompile(`(?i)((?:^|[?&;\s,{"'])(?:access_token|refresh_token|id_token|private_token|token|api_key|apikey|client_secret|secret|password|passwd|pwd)["']?\s*[=:]\s*["']?)[^&\s'"\\,;}]+`), keep: 1},
	// A URL's whole userinfo: scheme://user:secret@host and scheme://token@host.
	{re: regexp.MustCompile(`(?i)(\b[a-z][a-z0-9+.-]*://)[^\s/?#@'"\\]+(@)`), keep: 2},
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

// inputRules apply to stored tool inputs only, on top of rules: a kept input
// is a command or query, where any key-named value is a credential, while a
// response's "key" is often data (an issue key, a sort key).
var inputRules = []rule{
	// A JSON string member whose key ends in "key", written inside a string.
	{re: regexp.MustCompile(`(?i)(\\?"[a-z0-9_-]*key\\?"\s*:\s*\\?")(?:[^"\\]|\\[^"])+`), keep: 1},
	// A key= query or form parameter.
	{re: regexp.MustCompile(`(?i)([?&;\s'"]key=)[^&\s'"\\]+`), keep: 1},
}

// Text returns s with every credential-shaped substring replaced by Marker,
// and how many replacements were made.
func Text(s string) (string, int) {
	s, n := curlFlags(s)
	s, m := apply(s, rules)
	return s, n + m
}

// InputText is Text for a stored tool input: it also applies inputRules.
func InputText(s string) (string, int) {
	s, n := Text(s)
	s, m := apply(s, inputRules)
	return s, n + m
}

func apply(s string, rules []rule) (string, int) {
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

// curlProgram finds a curl invocation: the word curl as a command, not part
// of a longer name (libcurl, curl-config).
var curlProgram = regexp.MustCompile(`(?:^|[\s/;|&(` + "`" + `'"])(curl)(?:\s|$)`)

// curlFlag matches a curl credential flag and its value: -u/--user,
// -b/--cookie and --oauth2-bearer, separated by spaces or "=", the value bare
// or quoted. The flag must stand alone, so --user-agent does not match.
var curlFlag = regexp.MustCompile(`((?:^|\s)(?:-u|--user|-b|--cookie|--oauth2-bearer)(?:\s+|=))(?:'[^']*'|"[^"]*"|[^\s'"\\]+)`)

// curlFlags redacts curl credential flags, but only inside a curl
// invocation: from the word curl to the end of its command (an unquoted ;, |,
// & or newline). The same flags of other programs are left alone.
func curlFlags(s string) (string, int) {
	locs := curlProgram.FindAllStringSubmatchIndex(s, -1)
	if locs == nil {
		return s, 0
	}
	var b strings.Builder
	n, last := 0, 0
	for _, loc := range locs {
		start := loc[2] // the word curl itself
		if start < last {
			continue // inside the previous curl command
		}
		end := commandEnd(s, start)
		b.WriteString(s[last:start])
		seg := curlFlag.ReplaceAllStringFunc(s[start:end], func(m string) string {
			sub := curlFlag.FindStringSubmatch(m)
			if strings.TrimPrefix(m, sub[1]) == Marker {
				return m
			}
			n++
			return sub[1] + Marker
		})
		b.WriteString(seg)
		last = end
	}
	b.WriteString(s[last:])
	return b.String(), n
}

// commandEnd returns the index of the first unquoted command separator (;,
// |, &, newline) at or after start, or len(s).
func commandEnd(s string, start int) int {
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == ';' || c == '|' || c == '&' || c == '\n':
			return i
		}
	}
	return len(s)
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

// InputSecretKey reports a JSON object key of a tool input whose value is a
// secret: a SecretKey, or any key ending in "key" (private_key, secretKey).
func InputSecretKey(k string) bool {
	return SecretKey(k) || strings.HasSuffix(strings.ToLower(k), "key")
}

// Value redacts every string inside a decoded JSON value in place: string
// values under a secret-named key are replaced whole, other strings by Text.
// It returns the (possibly new) value and the number of replacements.
func Value(v any) (any, int) { return value(v, Text, SecretKey) }

// InputValue is Value for a stored tool input: it uses InputText and
// InputSecretKey, so key= parameters and *key members are redacted too.
func InputValue(v any) (any, int) { return value(v, InputText, InputSecretKey) }

func value(v any, text func(string) (string, int), secret func(string) bool) (any, int) {
	switch x := v.(type) {
	case string:
		return text(x)
	case []any:
		total := 0
		for i := range x {
			var n int
			x[i], n = value(x[i], text, secret)
			total += n
		}
		return x, total
	case map[string]any:
		total := 0
		for k, item := range x {
			if s, ok := item.(string); ok && secret(k) && s != "" && s != Marker {
				x[k] = Marker
				total++
				continue
			}
			var n int
			x[k], n = value(item, text, secret)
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
	return rawJSON(raw, Value)
}

// InputJSON is JSON for a stored tool input: it applies InputValue.
func InputJSON(raw json.RawMessage) (out json.RawMessage, n int, ok bool) {
	return rawJSON(raw, InputValue)
}

func rawJSON(raw json.RawMessage, redactValue func(any) (any, int)) (out json.RawMessage, n int, ok bool) {
	if len(raw) == 0 {
		return raw, 0, true
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return raw, 0, false
	}
	v, n = redactValue(v)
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
