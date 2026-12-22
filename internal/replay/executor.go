package replay

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/jymchng/mockllm/internal/apierrors"
	"github.com/jymchng/mockllm/internal/matchutil"
	"github.com/jymchng/mockllm/internal/transcript"
)

// hopByHopHeaders must not be reproduced on replayed responses; transport
// framing is recalculated (PRD section 15.2).
var hopByHopHeaders = map[string]struct{}{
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
	if _, ok := hopByHopHeaders[lk]; ok {
		return true
	}
	return strings.HasPrefix(lk, "proxy-")
}

// responseBytes returns the exact application-visible response bytes.
// Raw response data is authoritative for replay (PRD invariant 9).
func responseBytes(inter *transcript.CanonicalInteraction) []byte {
	if len(inter.Response.BodyRaw) > 0 {
		return inter.Response.BodyRaw
	}
	if b, ok := matchutil.RawBody(inter.Response.Body); ok {
		return b
	}
	if inter.Response.Body == nil {
		return nil
	}
	b, err := json.Marshal(inter.Response.Body)
	if err != nil {
		return nil
	}
	return b
}

// execute writes the recorded response with application-level fidelity:
// recorded status, body bytes, content type, and relevant headers.
func (s *Service) execute(w http.ResponseWriter, inter *transcript.CanonicalInteraction, preserveTiming bool, speed float64) *apierrors.Error {
	w.Header().Set(HeaderReplay, "true")
	for k, vals := range inter.Response.Headers {
		lk := strings.ToLower(k)
		if isHopByHop(lk) || lk == "content-length" {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	if inter.Streaming {
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(inter.Response.Status)
		return s.replayStream(w, inter.Events, preserveTiming, speed)
	}
	body := responseBytes(inter)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(inter.Response.Status)
	if len(body) > 0 {
		if _, err := w.Write(body); err != nil {
			// Headers already sent; the client went away mid-response.
			s.log.Debug("replay response write failed", "error", err)
		}
	}
	return nil
}
