// Package redact implements configurable sensitive-data redaction for
// headers and JSON request/response bodies before persistence.
package redact

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mockllm/mockllm/internal/matchutil"
)

// RedactedValue replaces redacted values.
const RedactedValue = "[REDACTED]"

// Redactor applies configured redaction policies.
type Redactor struct {
	headerKeys map[string]struct{}
	paths      [][]string
}

// New builds a Redactor from configuration. Header names are
// case-insensitive; JSON paths use the limited "$.a.b[*].c" syntax.
func New(redactHeaders []string, redactJSONPaths []string) *Redactor {
	h := map[string]struct{}{}
	for _, k := range redactHeaders {
		k = strings.ToLower(strings.TrimSpace(k))
		if k != "" {
			h[k] = struct{}{}
		}
	}
	var paths [][]string
	for _, p := range redactJSONPaths {
		if toks := matchutil.ParseJSONPath(p); len(toks) > 0 {
			paths = append(paths, toks)
		}
	}
	return &Redactor{headerKeys: h, paths: paths}
}

// RedactsHeader reports whether the header key is subject to redaction.
func (rd *Redactor) RedactsHeader(key string) bool {
	if rd == nil {
		return false
	}
	_, ok := rd.headerKeys[strings.ToLower(key)]
	return ok
}

// Headers returns a copy of h with all redacted header values replaced by
// RedactedValue. Header presence is preserved so structure remains visible.
func (rd *Redactor) Headers(h http.Header) http.Header {
	out := http.Header{}
	for k, vals := range h {
		if rd.RedactsHeader(k) {
			out[k] = []string{RedactedValue}
			continue
		}
		out[k] = append([]string(nil), vals...)
	}
	return out
}

// HeadersJSON returns redacted headers encoded as JSON.
func (rd *Redactor) HeadersJSON(h http.Header) []byte {
	b, err := json.Marshal(rd.Headers(h))
	if err != nil {
		return []byte("{}")
	}
	return b
}

// JSON returns a best-effort redacted copy of body. It reports whether any
// value was changed. Bodies that are not valid JSON are returned unchanged.
func (rd *Redactor) JSON(body []byte) ([]byte, bool) {
	if rd == nil || len(rd.paths) == 0 || len(body) == 0 {
		return body, false
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return body, false
	}
	changed := false
	for _, toks := range rd.paths {
		v2 := matchutil.SetPath(v, toks, func(old any) any {
			changed = true
			return RedactedValue
		})
		v = v2
	}
	if !changed {
		return body, false
	}
	out, err := json.Marshal(v)
	if err != nil {
		return body, false
	}
	return out, true
}
