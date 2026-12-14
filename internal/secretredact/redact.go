package secretredact

import (
	"bytes"
	"encoding/json"
	"html"
	"net/url"
	"slices"
	"strings"
)

const (
	Mask            = "••••"
	minSecretLength = 4
)

type Redactor struct {
	replacer *strings.Replacer
	needles  []string
}

func New(secrets []string) *Redactor {
	seen := map[string]bool{}
	var needles []string
	for _, s := range secrets {
		if len(s) < minSecretLength {
			continue
		}
		for _, v := range encodings(s) {
			if v != "" && !seen[v] {
				seen[v] = true
				needles = append(needles, v)
			}
		}
	}
	slices.SortFunc(needles, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(needles))
	for _, n := range needles {
		pairs = append(pairs, n, Mask)
	}
	return &Redactor{replacer: strings.NewReplacer(pairs...), needles: needles}
}

func encodings(s string) []string {
	jsonEscaped := func(escapeHTML bool) string {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(escapeHTML)
		enc.Encode(s)
		return strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(b.String(), `"`), "\n"), `"`)
	}
	return []string{
		s,
		jsonEscaped(false),
		jsonEscaped(true),
		url.QueryEscape(s),
		url.PathEscape(s),
		strings.ReplaceAll(url.QueryEscape(s), "+", "%20"),
		html.EscapeString(s),
	}
}

func (r *Redactor) Empty() bool {
	return r == nil || len(r.needles) == 0
}

func (r *Redactor) Contains(s string) bool {
	if r.Empty() {
		return false
	}
	for _, n := range r.needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func (r *Redactor) String(s string) string {
	if !r.Contains(s) {
		return s
	}
	return r.replacer.Replace(s)
}

func (r *Redactor) JSONLine(line []byte) []byte {
	if r.Empty() {
		return line
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	var msg any
	if err := dec.Decode(&msg); err != nil {
		return []byte(r.String(string(line)))
	}
	changed := false
	msg = r.value(msg, &changed)
	if !changed {
		return line
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(msg); err != nil {
		return []byte(r.String(string(line)))
	}
	out := bytes.TrimSuffix(b.Bytes(), []byte("\n"))
	if bytes.HasSuffix(line, []byte("\n")) {
		out = append(out, '\n')
	}
	return out
}

func (r *Redactor) value(v any, changed *bool) any {
	switch t := v.(type) {
	case string:
		if !r.Contains(t) {
			return t
		}
		*changed = true
		return r.replacer.Replace(t)
	case []any:
		for i := range t {
			t[i] = r.value(t[i], changed)
		}
		return t
	case map[string]any:
		_, binary := t["mimeType"]
		for k, item := range t {
			if binary && (k == "data" || k == "blob") {
				continue
			}
			t[k] = r.value(item, changed)
		}
		return t
	}
	return v
}
