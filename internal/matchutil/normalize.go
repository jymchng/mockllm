// Package matchutil implements deterministic request normalization and
// hashing used by both transcript compilation and replay matching so that
// both engines always agree on what "the same request" means.
package matchutil

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"
)

// BuiltinExcludedHeaders are always excluded from canonical request
// comparison: transport-only headers, credentials, and volatile identifiers.
var BuiltinExcludedHeaders = map[string]struct{}{
	"authorization":     {},
	"x-api-key":         {},
	"api-key":           {},
	"cookie":            {},
	"x-request-id":      {},
	"x-trace-id":        {},
	"traceparent":       {},
	"tracestate":        {},
	"x-b3-traceid":      {},
	"x-b3-spanid":       {},
	"user-agent":        {},
	"content-length":    {},
	"accept-encoding":   {},
	"connection":        {},
	"keep-alive":        {},
	"transfer-encoding": {},
	"te":                {},
	"trailer":           {},
	"upgrade":           {},
	"expect":            {},
	"host":              {},
}

// IsControlHeader reports whether the header is a MockLLM control header
// (X-Mock-*) that must never be forwarded upstream nor used for matching.
func IsControlHeader(key string) bool {
	return strings.HasPrefix(strings.ToLower(key), "x-mock-")
}

// Normalizer builds canonical request representations. Extra exclusions come
// from replay.matching configuration and apply in "normalized" mode.
type Normalizer struct {
	extraHeaders map[string]struct{}
	extraPaths   [][]string
}

// NewNormalizer builds a normalizer with additional ignored headers and JSON
// paths (in addition to the builtin exclusions).
func NewNormalizer(ignoredHeaders []string, ignoredJSONPaths []string) *Normalizer {
	h := map[string]struct{}{}
	for _, k := range ignoredHeaders {
		k = strings.ToLower(strings.TrimSpace(k))
		if k != "" {
			h[k] = struct{}{}
		}
	}
	var paths [][]string
	for _, p := range ignoredJSONPaths {
		if toks := ParseJSONPath(p); len(toks) > 0 {
			paths = append(paths, toks)
		}
	}
	return &Normalizer{extraHeaders: h, extraPaths: paths}
}

// CanonicalRequest builds the canonical representation of an incoming
// provider request. The result must be JSON-marshalable and stable.
func (n *Normalizer) CanonicalRequest(provider, method, path, query string, headers http.Header, body []byte) map[string]any {
	return CanonicalRequestMap(provider, method, path, CanonicalQuery(query), n.CanonicalHeaders(headers), n.canonicalBodyWithExtras(body))
}

// CanonicalHeaders applies builtin, configured, and control-header
// exclusions to a headers map (http.Header is map[string][]string).
func (n *Normalizer) CanonicalHeaders(m map[string][]string) map[string][]string {
	out := map[string][]string{}
	for k, vals := range m {
		lk := strings.ToLower(k)
		if _, drop := BuiltinExcludedHeaders[lk]; drop {
			continue
		}
		if _, drop := n.extraHeaders[lk]; drop {
			continue
		}
		if IsControlHeader(lk) {
			continue
		}
		out[lk] = append([]string(nil), vals...)
	}
	return out
}

// CanonicalQuery canonicalizes a raw query string (sorted, escaped).
func CanonicalQuery(raw string) string { return canonicalQuery(raw) }

// CanonicalRequestMap assembles the canonical request map with an
// already-canonical body value.
func CanonicalRequestMap(provider, method, path, query string, headers map[string][]string, body any) map[string]any {
	return map[string]any{
		"provider": strings.ToLower(provider),
		"method":   strings.ToUpper(method),
		"path":     path,
		"query":    query,
		"headers":  headers,
		"body":     body,
	}
}

// CanonicalFromStored applies configured extra exclusions to an already
// canonical (stored) request map so both sides hash identically.
func (n *Normalizer) CanonicalFromStored(stored map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range stored {
		out[k] = v
	}
	if hs, ok := out["headers"].(map[string]any); ok {
		headers := map[string]any{}
		for k, v := range hs {
			if _, drop := n.extraHeaders[strings.ToLower(k)]; drop {
				continue
			}
			headers[k] = v
		}
		out["headers"] = headers
	}
	if n.extraPaths != nil {
		out["body"] = applyPaths(out["body"], n.extraPaths, func(old any) any { return nil })
	}
	return out
}

// Hash returns the sha256 hex digest of the stable JSON encoding of canon.
func (n *Normalizer) Hash(canon map[string]any) (string, error) {
	b, err := json.Marshal(canon)
	if err != nil {
		return "", err
	}
	return HashBytes(b), nil
}

func (n *Normalizer) canonicalBodyWithExtras(body []byte) any {
	v := CanonicalBody(body)
	if n.extraPaths != nil {
		v = applyPaths(v, n.extraPaths, func(old any) any { return nil })
	}
	return v
}

// CanonicalBody converts raw bytes into a stable JSON value: parsed JSON when
// possible, a plain string for UTF-8 text, or a base64 wrapper for binary.
func CanonicalBody(body []byte) any {
	if len(body) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(body, &v); err == nil {
		return v
	}
	if utf8.Valid(body) && !strings.ContainsRune(string(body), 0) {
		return string(body)
	}
	return map[string]string{"$base64": base64.StdEncoding.EncodeToString(body)}
}

// RawBody reverses CanonicalBody back into raw bytes for replay fidelity
// checks. It returns ok=false when the value did not originate from bytes.
func RawBody(v any) ([]byte, bool) {
	switch t := v.(type) {
	case nil:
		return nil, true
	case string:
		return []byte(t), true
	case map[string]any:
		if b64, ok := t["$base64"].(string); ok && len(t) == 1 {
			out, err := base64.StdEncoding.DecodeString(b64)
			if err == nil {
				return out, true
			}
		}
	}
	return nil, false
}

func canonicalQuery(raw string) string {
	if raw == "" {
		return ""
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return raw
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for i, k := range keys {
		vs := append([]string(nil), vals[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			if i > 0 || sb.Len() > 0 {
				sb.WriteByte('&')
			}
			sb.WriteString(url.QueryEscape(k))
			sb.WriteByte('=')
			sb.WriteString(url.QueryEscape(v))
		}
	}
	return sb.String()
}

func canonicalHeaders(headers http.Header, extra map[string]struct{}) map[string][]string {
	out := map[string][]string{}
	for k, vals := range headers {
		lk := strings.ToLower(k)
		if _, drop := BuiltinExcludedHeaders[lk]; drop {
			continue
		}
		if _, drop := extra[lk]; drop {
			continue
		}
		if IsControlHeader(lk) {
			continue
		}
		out[lk] = append([]string(nil), vals...)
	}
	return out
}

// HashBytes returns the sha256 hex digest of b.
func HashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ParseJSONPath parses a limited JSONPath expression ("$.a.b", "$.a.items[*].b",
// "$") into traversal tokens. An "[*]" wildcard becomes a "[]" token applied
// to each element of the array at that position.
func ParseJSONPath(p string) []string {
	p = strings.TrimSpace(p)
	if p == "" || p == "$" {
		return []string{}
	}
	p = strings.TrimPrefix(p, "$")
	p = strings.TrimPrefix(p, ".")
	parts := strings.Split(p, ".")
	tokens := make([]string, 0, len(parts)+2)
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.HasSuffix(part, "[*]") {
			part = strings.TrimSuffix(part, "[*]")
			if part != "" {
				tokens = append(tokens, part)
			}
			tokens = append(tokens, "[]")
			continue
		}
		tokens = append(tokens, part)
	}
	return tokens
}

// applyPaths walks v applying fn at each of the paths.
func applyPaths(v any, paths [][]string, fn func(any) any) any {
	for _, toks := range paths {
		v = SetPath(v, toks, fn)
	}
	return v
}

// SetPath replaces the value at the given JSON path with fn(old). Wildcard
// "[]" tokens apply to every array element. Map values are mutated in place.
func SetPath(v any, tokens []string, fn func(any) any) any {
	if len(tokens) == 0 {
		return v
	}
	tok := tokens[0]
	switch node := v.(type) {
	case map[string]any:
		if tok == "[]" {
			// Wildcard over object values is not supported; ignore.
			return v
		}
		child, ok := node[tok]
		if !ok {
			return v
		}
		if len(tokens) == 1 {
			node[tok] = fn(child)
			return v
		}
		node[tok] = SetPath(child, tokens[1:], fn)
		return v
	case []any:
		if tok != "[]" {
			return v
		}
		for i, child := range node {
			if len(tokens) == 1 {
				node[i] = fn(child)
				continue
			}
			node[i] = SetPath(child, tokens[1:], fn)
		}
		return v
	default:
		return v
	}
}

// RemovePath replaces the value at the given path with null.
func RemovePath(v any, tokens []string) any {
	return SetPath(v, tokens, func(any) any { return nil })
}
