// Package proxy implements the transparent recording proxy that forwards
// application traffic to upstream providers while capturing interactions.
package proxy

import (
	"net/http"
	"strings"
)

// hopByHop lists headers that must never be forwarded in either direction
// (RFC 7230 section 6.1).
var hopByHop = map[string]struct{}{
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"transfer-encoding":   {},
	"upgrade":             {},
}

func isHopByHop(k string) bool {
	lk := strings.ToLower(k)
	if _, ok := hopByHop[lk]; ok {
		return true
	}
	return strings.HasPrefix(lk, "proxy-")
}

// FilterRequestHeaders prepares application headers for the upstream
// provider: hop-by-hop headers and MockLLM control headers (X-Mock-*) are
// never forwarded upstream (PRD section 10.3).
func FilterRequestHeaders(h http.Header) http.Header {
	out := http.Header{}
	for k, vals := range h {
		lk := strings.ToLower(k)
		if isHopByHop(lk) || strings.HasPrefix(lk, "x-mock-") || lk == "host" || lk == "content-length" {
			continue
		}
		out[k] = append([]string(nil), vals...)
	}
	return out
}

// FilterResponseHeaders prepares upstream response headers for the client,
// dropping hop-by-hop headers; framing is recalculated.
func FilterResponseHeaders(h http.Header) http.Header {
	out := http.Header{}
	for k, vals := range h {
		if isHopByHop(strings.ToLower(k)) {
			continue
		}
		out[k] = append([]string(nil), vals...)
	}
	return out
}

func isEventStream(h http.Header) bool {
	return strings.HasPrefix(strings.ToLower(h.Get("Content-Type")), "text/event-stream")
}

type flushWriter struct {
	w http.ResponseWriter
}

func (fw *flushWriter) Write(p []byte) (int, error) {
	n, err := fw.w.Write(p)
	if f, ok := fw.w.(http.Flusher); ok {
		f.Flush()
	}
	return n, err
}
