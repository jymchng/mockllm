// Package transcript implements the canonical transcript format
// (PRD section 12.2), registration with immutability and content hashing,
// compilation from recordings, import/export, and subscriptions.
package transcript

// CanonicalVersion is the only canonical transcript format version.
const CanonicalVersion = "1.0"

// Replay session statuses.
const (
	SessionStatusActive = "active"
	SessionStatusClosed = "closed"
)

// Transcript status values.
const (
	StatusReady      = "ready"
	StatusRegistered = "registered"
)

// Canonical is the canonical internal transcript representation. It retains
// provider-specific request and response payloads verbatim, plus raw
// response bytes for exact replay fidelity (PRD invariant 9).
type Canonical struct {
	Version             string                 `json:"version"`
	ID                  string                 `json:"id"`
	Name                string                 `json:"name"`
	CreatedAt           string                 `json:"created_at"`
	SourceRecordingID   string                 `json:"source_recording_id,omitempty"`
	Providers           []string               `json:"providers"`
	Redacted            bool                   `json:"redacted,omitempty"`
	Interactions        []CanonicalInteraction `json:"interactions"`
	ReplayConfiguration *ReplayConfiguration   `json:"replay_configuration,omitempty"`
}

// ReplayConfiguration carries optional replay hints stored with the
// transcript.
type ReplayConfiguration struct {
	Mode                 string   `json:"mode,omitempty"`
	PreserveStreamTiming *bool    `json:"preserve_stream_timing,omitempty"`
	SpeedMultiplier      *float64 `json:"speed_multiplier,omitempty"`
}

// CanonicalInteraction is one recorded request/response exchange in
// canonical form.
type CanonicalInteraction struct {
	ID                    string            `json:"id"`
	Sequence              int64             `json:"sequence"`
	Provider              string            `json:"provider"`
	Method                string            `json:"method"`
	Path                  string            `json:"path"`
	Query                 string            `json:"query,omitempty"`
	Key                   string            `json:"key,omitempty"`
	RecordedInteractionID string            `json:"recorded_interaction_id,omitempty"`
	Request               CanonicalRequest  `json:"request"`
	Response              CanonicalResponse `json:"response"`
	Streaming             bool              `json:"streaming"`
	Events                []CanonicalEvent  `json:"events,omitempty"`
	Timing                *CanonicalTiming  `json:"timing,omitempty"`
	Error                 string            `json:"error,omitempty"`
	CaptureStatus         string            `json:"capture_status,omitempty"`
}

// CanonicalRequest is the captured request. Headers are redacted per
// policy; Body is the normalized JSON value used for deterministic matching.
type CanonicalRequest struct {
	Headers map[string][]string `json:"headers"`
	Body    any                 `json:"body"`
}

// CanonicalResponse is the captured response. BodyRaw (base64 in JSON)
// preserves the exact application-visible response bytes and is
// authoritative for replay; Body is the normalized form for inspection.
type CanonicalResponse struct {
	Status  int                 `json:"status"`
	Headers map[string][]string `json:"headers"`
	Body    any                 `json:"body"`
	BodyRaw []byte              `json:"body_raw,omitempty"`
}

// CanonicalEvent is one captured SSE event. RawData is authoritative for
// replay; ParsedData exists for indexing, diagnostics, and inspection
// (PRD section 11.2).
type CanonicalEvent struct {
	Sequence          int64  `json:"sequence"`
	TimestampOffsetMs int64  `json:"timestamp_offset_ms"`
	EventType         string `json:"event_type"`
	RawData           string `json:"raw_data"`
	ParsedData        any    `json:"parsed_data,omitempty"`
}

// CanonicalTiming records interaction duration.
type CanonicalTiming struct {
	DurationMs int64 `json:"duration_ms"`
}

// Meta is the transcript metadata summary.
type Meta struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Version           int64    `json:"version"`
	ContentHash       string   `json:"content_hash"`
	Status            string   `json:"status"`
	Replayable        bool     `json:"replayable"`
	InteractionCount  int64    `json:"interaction_count"`
	Providers         []string `json:"providers"`
	SourceRecordingID string   `json:"source_recording_id,omitempty"`
	CreatedAt         string   `json:"created_at"`
	Redacted          bool     `json:"redacted,omitempty"`
}

// Export wraps a canonical transcript with its metadata for portability
// (PRD section 26.1).
type Export struct {
	Transcript *Canonical `json:"transcript"`
	Meta       *Meta      `json:"meta,omitempty"`
}
