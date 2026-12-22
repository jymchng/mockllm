package replay

import (
	"net/http"
	"time"

	"github.com/mockllm/mockllm/internal/apierrors"
	"github.com/mockllm/mockllm/internal/observability"
	"github.com/mockllm/mockllm/internal/transcript"
)

// replayStream writes recorded SSE events in order with optional recorded
// timing scaled by the speed multiplier (PRD sections 11.3, 15.1).
//
// Transport limitation (PRD section 15.1): replay reproduces recorded body
// bytes and SSE event data, not TCP packet boundaries or network-level
// delivery timing.
func (s *Service) replayStream(w http.ResponseWriter, events []transcript.CanonicalEvent, preserveTiming bool, speed float64) *apierrors.Error {
	flusher, _ := w.(http.Flusher)
	start := time.Now()
	for i := range events {
		ev := &events[i]
		if preserveTiming && speed > 0 {
			target := time.Duration(float64(ev.TimestampOffsetMs)/speed) * time.Millisecond
			if wait := target - time.Since(start); wait > 0 {
				time.Sleep(wait)
			}
		}
		if _, err := w.Write([]byte(ev.RawData + "\n\n")); err != nil {
			s.log.Debug("stream replay client disconnected", "error", err)
			return nil
		}
		if flusher != nil {
			flusher.Flush()
		}
		s.metrics.Add(observability.MetricStreamEvents, 1, map[string]string{"direction": "replay"})
	}
	return nil
}
