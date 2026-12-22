// Package storage defines the persistence contracts (relational store and
// blob store) shared by the recording, transcript, and replay engines, plus
// the concrete in-memory, SQLite, and PostgreSQL implementations.
package storage

import (
	"context"
	"errors"
	"strconv"
	"time"
)

// ErrNotFound is returned when a requested entity does not exist.
var ErrNotFound = errors.New("storage: not found")

// NowUTC returns the canonical storage timestamp format (RFC3339, UTC).
func NowUTC() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// Recording is a recording session entity (PRD section 17.1).
type Recording struct {
	ID            string
	TenantID      string
	Name          string
	Status        string
	Providers     []string
	Configuration map[string]any
	Error         string
	StartedAt     string
	StoppedAt     string
	CreatedAt     string
	UpdatedAt     string
}

// RecordedInteraction is one captured request/response exchange
// (PRD section 17.2). Body fields are transient: they are filled by the
// service layer from the blob store.
type RecordedInteraction struct {
	ID              string
	RecordingID     string
	Sequence        int64
	Provider        string
	Method          string
	Path            string
	Query           string
	RequestHeaders  []byte // JSON object
	RequestBodyRef  string
	RequestHash     string
	RequestBody     []byte // transient
	ResponseStatus  int
	ResponseHeaders []byte // JSON object
	ResponseBodyRef string
	ResponseHash    string
	ResponseBody    []byte // transient
	IsStreaming     bool
	StartedAt       string
	CompletedAt     string
	DurationMs      int64
	Error           string
	CaptureStatus   string
	CreatedAt       string
	Events          []*StreamEvent // transient
}

// StreamEvent is one captured SSE event (PRD section 17.3). RawData is
// transient and resolved from the blob store.
type StreamEvent struct {
	ID                string
	InteractionID     string
	Sequence          int64
	EventType         string
	RawDataRef        string
	RawData           []byte // transient
	ParsedData        string
	TimestampOffsetMs int64
	CreatedAt         string
}

// Transcript is a registered transcript entity (PRD section 17.4).
type Transcript struct {
	ID                string
	TenantID          string
	Name              string
	Version           int64
	SourceRecordingID string
	ContentHash       string
	Status            string
	Replayable        bool
	InteractionCount  int64
	Providers         []string
	CreatedAt         string
}

// TranscriptInteraction is one interaction row of a registered transcript
// (PRD section 17.5). RequestJSON is the canonical normalized request used
// for deterministic matching.
type TranscriptInteraction struct {
	ID                    string
	TranscriptID          string
	Sequence              int64
	RecordedInteractionID string
	Provider              string
	Method                string
	Path                  string
	Query                 string
	RequestJSON           string
	RequestHash           string
	ResponseStatus        int
	IsStreaming           bool
	CreatedAt             string
}

// ReplaySession is one independent replay cursor over a transcript
// (PRD section 17.6).
type ReplaySession struct {
	ID           string
	TenantID     string
	TranscriptID string
	Name         string
	Status       string
	Cursor       int64
	Auto         bool
	CreatedAt    string
	UpdatedAt    string
	ClosedAt     string
}

// ReplayExecution records one replay attempt (PRD section 17.7).
type ReplayExecution struct {
	ID             string
	SessionID      string
	InteractionID  string
	RequestHash    string
	Status         string
	StartedAt      string
	CompletedAt    string
	MismatchReason string
}

// RecordingFilter narrows ListRecordings results.
type RecordingFilter struct {
	Status string
	Limit  int
}

// Store is the relational persistence contract for recordings, transcripts,
// and replay sessions. Implementations: memstore (memory), sqlstore with
// SQLite, and sqlstore with PostgreSQL.
type Store interface {
	Ping(ctx context.Context) error
	Close() error

	CreateRecording(ctx context.Context, rec *Recording) error
	GetRecording(ctx context.Context, id string) (*Recording, error)
	ListRecordings(ctx context.Context, f RecordingFilter) ([]*Recording, error)
	UpdateRecording(ctx context.Context, rec *Recording) error
	DeleteRecording(ctx context.Context, id string) error
	MarkActiveRecordingsIncomplete(ctx context.Context, reason string) error

	CreateInteraction(ctx context.Context, in *RecordedInteraction) error
	GetInteraction(ctx context.Context, recordingID, id string) (*RecordedInteraction, error)
	ListInteractions(ctx context.Context, recordingID string) ([]*RecordedInteraction, error)

	CreateStreamEvents(ctx context.Context, interactionID string, events []*StreamEvent) error
	ListStreamEvents(ctx context.Context, interactionID string) ([]*StreamEvent, error)

	CreateTranscript(ctx context.Context, t *Transcript, interactions []*TranscriptInteraction) error
	GetTranscript(ctx context.Context, id string) (*Transcript, error)
	GetTranscriptBySourceHash(ctx context.Context, sourceRecordingID, contentHash string) (*Transcript, error)
	ListTranscripts(ctx context.Context) ([]*Transcript, error)
	DeleteTranscript(ctx context.Context, id string) error
	ListTranscriptInteractions(ctx context.Context, transcriptID string) ([]*TranscriptInteraction, error)

	CreateSession(ctx context.Context, s *ReplaySession) error
	GetSession(ctx context.Context, id string) (*ReplaySession, error)
	ListSessions(ctx context.Context, transcriptID string) ([]*ReplaySession, error)
	UpdateSession(ctx context.Context, s *ReplaySession) error
	// CompareAndSwapCursor atomically advances the session cursor when it
	// still equals expect, returning whether the swap happened.
	CompareAndSwapCursor(ctx context.Context, sessionID string, expect, next int64) (bool, error)

	CreateExecution(ctx context.Context, e *ReplayExecution) error
	UpdateExecution(ctx context.Context, e *ReplayExecution) error
	ListExecutions(ctx context.Context, sessionID string) ([]*ReplayExecution, error)
}

// BlobStore stores large payloads (request/response bodies, raw stream
// events, canonical transcript documents) separately from relational
// metadata (PRD section 17.8).
type BlobStore interface {
	Put(ctx context.Context, key string, data []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
	DeletePrefix(ctx context.Context, prefix string) error
}

// Blob key helpers keep blob layout consistent across engines.
func InteractionRequestKey(recordingID, interactionID string) string {
	return "rec/" + recordingID + "/int/" + interactionID + "/request"
}

func InteractionResponseKey(recordingID, interactionID string) string {
	return "rec/" + recordingID + "/int/" + interactionID + "/response"
}

func StreamEventKey(recordingID, interactionID string, seq int64) string {
	return "rec/" + recordingID + "/int/" + interactionID + "/event/" + FormatSeq(seq)
}

func TranscriptCanonicalKey(transcriptID string) string {
	return "tr/" + transcriptID + "/canonical.json"
}

func FormatSeq(seq int64) string {
	return strconv.FormatInt(seq, 10)
}
