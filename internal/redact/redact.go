// Package redact replaces secret values with [REDACTED:NAME] markers.
package redact

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

// MinLen is the shortest value that is redacted; shorter values would mangle output.
const MinLen = 4

// Secret is a value to hide and the name shown in its place.
type Secret struct{ Name, Value string }

// Redactor replaces known secret values.
type Redactor struct{ r *strings.Replacer }

// New returns a Redactor for secrets.
func New(secrets []Secret) *Redactor {
	var pairs []Secret // Value is the text to replace
	for _, s := range secrets {
		if len(s.Value) < MinLen {
			continue
		}
		pairs = append(pairs, s)
		// Also catch the value as it appears inside JSON strings.
		if q, _ := json.Marshal(s.Value); string(q[1:len(q)-1]) != s.Value {
			pairs = append(pairs, Secret{s.Name, string(q[1 : len(q)-1])})
		}
	}
	// Longer values first, so a secret containing another is replaced whole.
	sort.SliceStable(pairs, func(i, j int) bool { return len(pairs[i].Value) > len(pairs[j].Value) })
	args := make([]string, 0, 2*len(pairs))
	for _, p := range pairs {
		args = append(args, p.Value, "[REDACTED:"+p.Name+"]")
	}
	return &Redactor{r: strings.NewReplacer(args...)}
}

// String redacts s.
func (r *Redactor) String(s string) string { return r.r.Replace(s) }

// Bytes redacts b.
func (r *Redactor) Bytes(b []byte) []byte { return []byte(r.r.Replace(string(b))) }

var tokenKey = regexp.MustCompile(`(?i)token|key|secret|access|refresh|password`)

// LoginFileSecrets returns the token values in a JSON login file, named by their keys.
func LoginFileSecrets(data []byte) []Secret {
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	var out []Secret
	var walk func(key string, v any)
	walk = func(key string, v any) {
		switch t := v.(type) {
		case map[string]any:
			for k, child := range t {
				walk(k, child)
			}
		case []any:
			for _, child := range t {
				walk(key, child)
			}
		case string:
			if tokenKey.MatchString(key) && len(t) >= 8 {
				out = append(out, Secret{key, t})
			}
		}
	}
	walk("", v)
	return out
}
