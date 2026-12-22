// Package recording implements the recording engine: recording session
// lifecycle, transparent upstream capture, streaming capture, bounded
// asynchronous persistence, and recording inspection APIs.
package recording

import (
	"github.com/mockllm/mockllm/internal/apierrors"
)

// Recording lifecycle states (PRD section 18).
const (
	StatusCreated    = "created"
	StatusActive     = "active"
	StatusPaused     = "paused"
	StatusStopping   = "stopping"
	StatusStopped    = "stopped"
	StatusCompiling  = "compiling"
	StatusCompiled   = "compiled"
	StatusFailed     = "failed"
	StatusIncomplete = "incomplete"
	StatusDeleted    = "deleted"
)

var allowedTransitions = map[string]map[string]bool{
	StatusCreated:    {StatusActive: true},
	StatusActive:     {StatusPaused: true, StatusStopping: true, StatusFailed: true, StatusIncomplete: true},
	StatusPaused:     {StatusActive: true, StatusStopping: true, StatusIncomplete: true},
	StatusStopping:   {StatusStopped: true, StatusIncomplete: true},
	StatusStopped:    {StatusCompiling: true, StatusDeleted: true},
	StatusCompiling:  {StatusCompiled: true, StatusFailed: true},
	StatusIncomplete: {StatusCompiling: true, StatusDeleted: true},
	StatusCompiled:   {StatusDeleted: true},
	StatusFailed:     {StatusDeleted: true},
	StatusDeleted:    {},
}

// CanTransition reports whether from -> to is a valid lifecycle transition.
func CanTransition(from, to string) bool {
	m, ok := allowedTransitions[from]
	return ok && m[to]
}

func errInvalidTransition(from, to string) *apierrors.Error {
	return apierrors.Conflict(apierrors.CodeInvalidTransition, "cannot transition recording from %q to %q", from, to)
}

// CaptureSettings is the resolved capture configuration for one recording.
type CaptureSettings struct {
	Requests               bool
	Responses              bool
	Headers                bool
	Streaming              bool
	Timing                 bool
	ContinueOnCaptureError bool
	MaxBodySize            int64
}

type CaptureOverrides struct {
	Requests  *bool `json:"requests,omitempty"`
	Responses *bool `json:"responses,omitempty"`
	Headers   *bool `json:"headers,omitempty"`
	Streaming *bool `json:"streaming,omitempty"`
	Timing    *bool `json:"timing,omitempty"`
}

type RuntimeOverrides struct {
	ContinueOnCaptureError *bool  `json:"continue_on_capture_error,omitempty"`
	MaxBodySize            *int64 `json:"max_body_size,omitempty"`
}

// CreateRequest is the POST /mock/v1/recordings body (PRD section 10.2).
type CreateRequest struct {
	Name          string            `json:"name" validate:"required"`
	Providers     []string          `json:"providers,omitempty"`
	Capture       *CaptureOverrides `json:"capture,omitempty"`
	Configuration *RuntimeOverrides `json:"configuration,omitempty"`
}

// DTO is the recording representation returned by the admin API.
type DTO struct {
	RecordingID      string            `json:"recording_id"`
	Name             string            `json:"name"`
	Status           string            `json:"status"`
	TenantID         string            `json:"tenant_id,omitempty"`
	Providers        []string          `json:"providers"`
	CreatedAt        string            `json:"created_at"`
	StartedAt        string            `json:"started_at"`
	StoppedAt        string            `json:"stopped_at,omitempty"`
	InteractionCount int64             `json:"interaction_count"`
	CaptureErrors    int64             `json:"capture_errors"`
	Error            string            `json:"error,omitempty"`
	ProxyURLs        map[string]string `json:"proxy_urls"`
	Configuration    map[string]any    `json:"configuration,omitempty"`
}

// CompileRequest is the POST /mock/v1/recordings/{id}/compile body
// (PRD section 12.1).
type CompileRequest struct {
	Name                  string `json:"name" validate:"required"`
	IncludeStreaming      *bool  `json:"include_streaming,omitempty"`
	IncludeErrors         *bool  `json:"include_errors,omitempty"`
	ValidateReplayability *bool  `json:"validate_replayability,omitempty"`
}

// CompileResponse is the compile endpoint response.
type CompileResponse struct {
	TranscriptID     string `json:"transcript_id"`
	RecordingID      string `json:"recording_id"`
	Name             string `json:"name"`
	Status           string `json:"status"`
	InteractionCount int64  `json:"interaction_count"`
	Replayable       bool   `json:"replayable"`
	ContentHash      string `json:"content_hash"`
	CreatedAt        string `json:"created_at"`
}

// EventDTO is a captured stream event as returned by the interactions API.
type EventDTO struct {
	Sequence          int64  `json:"sequence"`
	EventType         string `json:"event_type"`
	RawData           string `json:"raw_data"`
	ParsedData        any    `json:"parsed_data,omitempty"`
	TimestampOffsetMs int64  `json:"timestamp_offset_ms"`
}

// InteractionDTO is a recorded interaction as returned by the admin API.
type InteractionDTO struct {
	InteractionID   string              `json:"interaction_id"`
	RecordingID     string              `json:"recording_id"`
	Sequence        int64               `json:"sequence"`
	Provider        string              `json:"provider"`
	Method          string              `json:"method"`
	Path            string              `json:"path"`
	Query           string              `json:"query,omitempty"`
	RequestHeaders  map[string][]string `json:"request_headers"`
	RequestBody     any                 `json:"request_body"`
	RequestHash     string              `json:"request_hash,omitempty"`
	ResponseStatus  int                 `json:"response_status"`
	ResponseHeaders map[string][]string `json:"response_headers"`
	ResponseBody    any                 `json:"response_body"`
	ResponseHash    string              `json:"response_hash,omitempty"`
	IsStreaming     bool                `json:"is_streaming"`
	StartedAt       string              `json:"started_at"`
	CompletedAt     string              `json:"completed_at"`
	DurationMs      int64               `json:"duration_ms"`
	Error           string              `json:"error,omitempty"`
	CaptureStatus   string              `json:"capture_status"`
	Events          []EventDTO          `json:"events,omitempty"`
}
