package recording

import (
	"net/http"
	"time"

	"github.com/mockllm/mockllm/internal/ids"
	"github.com/mockllm/mockllm/internal/matchutil"
	"github.com/mockllm/mockllm/internal/observability"
	"github.com/mockllm/mockllm/internal/storage"
)

// CapturedRequest carries what was captured from the application request.
type CapturedRequest struct {
	Provider  string
	Method    string
	Path      string
	Query     string
	Headers   http.Header
	Body      []byte
	StartedAt time.Time
}

// CapturedResponse carries what was captured from the upstream response.
type CapturedResponse struct {
	Status       int
	Headers      http.Header
	Body         []byte
	IsStreaming  bool
	Events       []*storage.StreamEvent
	CompletedAt  time.Time
	Error        string
	Truncated    bool
	ClientGone   bool
	TransportErr bool
}

// RecordInteraction assembles a RecordedInteraction from captured data and
// hands it to the bounded persistence queue. Request bodies, response
// bodies, and stream events are stored in blob storage; metadata rows are
// stored relationally (PRD sections 17.8, 33.3).
func (s *Service) RecordInteraction(recID string, seq int64, creq *CapturedRequest, cresp *CapturedResponse) {
	act := s.lookupActive(recID)
	if act == nil {
		s.log.Warn("dropping capture for unknown recording", "recording_id", recID)
		return
	}
	settings := act.settings
	now := storage.NowUTC()

	in := &storage.RecordedInteraction{
		ID:          ids.NewInteraction(),
		RecordingID: recID,
		Sequence:    seq,
		Provider:    creq.Provider,
		Method:      creq.Method,
		Path:        creq.Path,
		Query:       creq.Query,
		StartedAt:   creq.StartedAt.UTC().Format(time.RFC3339Nano),
		CompletedAt: cresp.CompletedAt.UTC().Format(time.RFC3339Nano),
		IsStreaming: cresp.IsStreaming,
		CreatedAt:   now,
	}
	if cresp.CompletedAt.After(creq.StartedAt) {
		in.DurationMs = cresp.CompletedAt.Sub(creq.StartedAt).Milliseconds()
	}

	status := captureStatusOK
	switch {
	case cresp.TransportErr:
		status = captureStatusError
	case cresp.ClientGone:
		status = captureStatusClientGone
	case cresp.Truncated:
		status = captureStatusTruncated
	}

	// Request capture.
	emptyHeaders := http.Header{}
	if settings.Requests {
		hdrs := creq.Headers
		if !settings.Headers {
			hdrs = emptyHeaders
		}
		in.RequestHeaders = s.redactor.HeadersJSON(hdrs)
		reqBody := creq.Body
		if len(reqBody) > 0 {
			if nb, changed := s.redactor.JSON(reqBody); changed {
				reqBody = nb
				status = captureStatusRedacted
			}
			in.RequestHash = matchutil.HashBytes(reqBody)
			in.RequestBodyRef = storage.InteractionRequestKey(recID, in.ID)
			in.RequestBody = reqBody
		}
	} else {
		in.RequestHeaders = []byte("{}")
	}

	// Response capture.
	if settings.Responses {
		hdrs := cresp.Headers
		if !settings.Headers {
			hdrs = emptyHeaders
		}
		in.ResponseHeaders = s.redactor.HeadersJSON(hdrs)
		respBody := cresp.Body
		if len(respBody) > 0 {
			if nb, changed := s.redactor.JSON(respBody); changed {
				respBody = nb
				status = captureStatusRedacted
			}
			in.ResponseHash = matchutil.HashBytes(respBody)
			in.ResponseBodyRef = storage.InteractionResponseKey(recID, in.ID)
			in.ResponseBody = respBody
		}
	} else {
		in.ResponseHeaders = []byte("{}")
	}

	if cresp.Error != "" {
		in.Error = cresp.Error
	}
	in.ResponseStatus = cresp.Status
	in.CaptureStatus = status

	// Stream event blob references.
	if settings.Streaming {
		for _, ev := range cresp.Events {
			ev.RawDataRef = storage.StreamEventKey(recID, in.ID, ev.Sequence)
		}
		in.Events = cresp.Events
		s.metrics.Add(observability.MetricStreamEvents, float64(len(cresp.Events)), map[string]string{"direction": "capture"})
	}

	s.enqueue(&persistTask{recID: recID, settings: settings, in: in})
}

// Capture status values stored on interactions.
const (
	captureStatusOK         = "ok"
	captureStatusTruncated  = "truncated"
	captureStatusRedacted   = "redacted"
	captureStatusClientGone = "client_disconnected"
	captureStatusError      = "error"
)
