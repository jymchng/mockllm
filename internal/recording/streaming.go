package recording

import (
	"io"
	"strings"
	"time"

	"github.com/mockllm/mockllm/internal/ids"
	"github.com/mockllm/mockllm/internal/sse"
	"github.com/mockllm/mockllm/internal/storage"
)

// StreamCapture forwards upstream bytes to the client while capturing raw
// data and SSE event boundaries (PRD sections 11.1-11.2). It never buffers
// the entire response: every Write forwards immediately and flushes.
type StreamCapture struct {
	dst           io.Writer
	flush         func()
	maxBody       int64
	captureTiming bool
	start         time.Time

	pending   string
	events    []*storage.StreamEvent
	seq       int64
	truncated bool
	total     int64
}

func NewStreamCapture(dst io.Writer, flush func(), maxBody int64, captureTiming bool, start time.Time) *StreamCapture {
	return &StreamCapture{
		dst:           dst,
		flush:         flush,
		maxBody:       maxBody,
		captureTiming: captureTiming,
		start:         start,
	}
}

// Write forwards p to the client, flushes, then captures the chunk.
func (sc *StreamCapture) Write(p []byte) (int, error) {
	n, werr := sc.dst.Write(p)
	if sc.flush != nil {
		sc.flush()
	}
	sc.ingest(p)
	return n, werr
}

func (sc *StreamCapture) ingest(p []byte) {
	if sc.truncated {
		return
	}
	if sc.maxBody >= 0 && sc.total+int64(len(p)) > sc.maxBody {
		sc.truncated = true
		return
	}
	sc.total += int64(len(p))
	sc.pending += string(p)
	events, rest := sse.Extract(sc.pending)
	sc.pending = rest
	now := storage.NowUTC()
	for i := range events {
		ev := events[i]
		sc.seq++
		var offset int64
		if sc.captureTiming {
			offset = time.Since(sc.start).Milliseconds()
		}
		sc.events = append(sc.events, &storage.StreamEvent{
			ID:                ids.NewStreamEvent(),
			Sequence:          sc.seq,
			EventType:         ev.EventType,
			RawData:           []byte(ev.Raw),
			ParsedData:        ev.Data,
			TimestampOffsetMs: offset,
			CreatedAt:         now,
		})
	}
}

// Finish flushes any trailing event that arrived without a final separator
// and returns the captured events plus whether the capture was truncated.
func (sc *StreamCapture) Finish() ([]*storage.StreamEvent, bool) {
	if !sc.truncated && strings.TrimSpace(sc.pending) != "" {
		ev := sse.ParseEvent(sc.pending)
		sc.seq++
		var offset int64
		if sc.captureTiming {
			offset = time.Since(sc.start).Milliseconds()
		}
		sc.events = append(sc.events, &storage.StreamEvent{
			ID:                ids.NewStreamEvent(),
			Sequence:          sc.seq,
			EventType:         ev.EventType,
			RawData:           []byte(ev.Raw),
			ParsedData:        ev.Data,
			TimestampOffsetMs: offset,
			CreatedAt:         storage.NowUTC(),
		})
		sc.pending = ""
	}
	return sc.events, sc.truncated
}
