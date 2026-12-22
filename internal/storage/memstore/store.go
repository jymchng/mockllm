// Package memstore implements the storage.Store contract entirely in
// memory. It backs the "memory" storage driver and unit tests.
package memstore

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/jymchng/mockllm/internal/storage"
)

// Store is an in-memory implementation of storage.Store.
type Store struct {
	mu sync.RWMutex

	recordings   map[string]*storage.Recording
	interactions map[string]*storage.RecordedInteraction
	streamEvents map[string][]*storage.StreamEvent
	transcripts  map[string]*storage.Transcript
	trInter      map[string][]*storage.TranscriptInteraction
	sessions     map[string]*storage.ReplaySession
	executions   map[string][]*storage.ReplayExecution
}

// New returns an empty in-memory store.
func New() *Store {
	return &Store{
		recordings:   map[string]*storage.Recording{},
		interactions: map[string]*storage.RecordedInteraction{},
		streamEvents: map[string][]*storage.StreamEvent{},
		transcripts:  map[string]*storage.Transcript{},
		trInter:      map[string][]*storage.TranscriptInteraction{},
		sessions:     map[string]*storage.ReplaySession{},
		executions:   map[string][]*storage.ReplayExecution{},
	}
}

func now() string { return storage.NowUTC() }

func (s *Store) Ping(_ context.Context) error { return nil }
func (s *Store) Close() error                 { return nil }

func cloneRecording(r *storage.Recording) *storage.Recording {
	out := *r
	out.Providers = append([]string(nil), r.Providers...)
	out.Configuration = copyMap(r.Configuration)
	return &out
}

func copyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneInteraction(i *storage.RecordedInteraction) *storage.RecordedInteraction {
	out := *i
	out.Events = nil
	return &out
}

func (s *Store) CreateRecording(_ context.Context, rec *storage.Recording) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordings[rec.ID] = cloneRecording(rec)
	return nil
}

func (s *Store) GetRecording(_ context.Context, id string) (*storage.Recording, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.recordings[id]
	if !ok {
		return nil, storage.ErrNotFound
	}
	return cloneRecording(rec), nil
}

func (s *Store) ListRecordings(_ context.Context, f storage.RecordingFilter) ([]*storage.Recording, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*storage.Recording
	for _, rec := range s.recordings {
		if f.Status != "" && rec.Status != f.Status {
			continue
		}
		out = append(out, cloneRecording(rec))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (s *Store) UpdateRecording(_ context.Context, rec *storage.Recording) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.recordings[rec.ID]; !ok {
		return storage.ErrNotFound
	}
	s.recordings[rec.ID] = cloneRecording(rec)
	return nil
}

func (s *Store) DeleteRecording(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.recordings, id)
	for iid, in := range s.interactions {
		if in.RecordingID == id {
			delete(s.interactions, iid)
			delete(s.streamEvents, iid)
		}
	}
	return nil
}

func (s *Store) MarkActiveRecordingsIncomplete(_ context.Context, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.recordings {
		switch rec.Status {
		case "active", "paused", "stopping":
			rec.Status = "incomplete"
			if rec.Error == "" {
				rec.Error = reason
			} else {
				rec.Error = rec.Error + "; " + reason
			}
			rec.UpdatedAt = now()
		}
	}
	return nil
}

func (s *Store) CreateInteraction(_ context.Context, in *storage.RecordedInteraction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.interactions[in.ID] = cloneInteraction(in)
	return nil
}

func (s *Store) GetInteraction(_ context.Context, recordingID, id string) (*storage.RecordedInteraction, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	in, ok := s.interactions[id]
	if !ok || in.RecordingID != recordingID {
		return nil, storage.ErrNotFound
	}
	return cloneInteraction(in), nil
}

func (s *Store) ListInteractions(_ context.Context, recordingID string) ([]*storage.RecordedInteraction, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*storage.RecordedInteraction
	for _, in := range s.interactions {
		if in.RecordingID != recordingID {
			continue
		}
		out = append(out, cloneInteraction(in))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })
	return out, nil
}

func (s *Store) CreateStreamEvents(_ context.Context, interactionID string, events []*storage.StreamEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range events {
		c := *ev
		c.InteractionID = interactionID
		s.streamEvents[interactionID] = append(s.streamEvents[interactionID], &c)
	}
	sort.Slice(s.streamEvents[interactionID], func(i, j int) bool {
		return s.streamEvents[interactionID][i].Sequence < s.streamEvents[interactionID][j].Sequence
	})
	return nil
}

func (s *Store) ListStreamEvents(_ context.Context, interactionID string) ([]*storage.StreamEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.streamEvents[interactionID]
	out := make([]*storage.StreamEvent, 0, len(src))
	for _, ev := range src {
		c := *ev
		out = append(out, &c)
	}
	return out, nil
}

func (s *Store) CreateTranscript(_ context.Context, t *storage.Transcript, ints []*storage.TranscriptInteraction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.transcripts[t.ID]; exists {
		return fmt.Errorf("transcript %s already exists", t.ID)
	}
	s.transcripts[t.ID] = &storage.Transcript{}
	*s.transcripts[t.ID] = *t
	s.transcripts[t.ID].Providers = append([]string(nil), t.Providers...)
	cp := make([]*storage.TranscriptInteraction, 0, len(ints))
	for _, ti := range ints {
		c := *ti
		cp = append(cp, &c)
	}
	s.trInter[t.ID] = cp
	return nil
}

func (s *Store) GetTranscript(_ context.Context, id string) (*storage.Transcript, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.transcripts[id]
	if !ok {
		return nil, storage.ErrNotFound
	}
	out := *t
	out.Providers = append([]string(nil), t.Providers...)
	return &out, nil
}

func (s *Store) GetTranscriptBySourceHash(_ context.Context, sourceRecordingID, contentHash string) (*storage.Transcript, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.transcripts {
		if t.SourceRecordingID == sourceRecordingID && t.ContentHash == contentHash {
			out := *t
			out.Providers = append([]string(nil), t.Providers...)
			return &out, nil
		}
	}
	return nil, storage.ErrNotFound
}

func (s *Store) ListTranscripts(_ context.Context) ([]*storage.Transcript, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*storage.Transcript
	for _, t := range s.transcripts {
		c := *t
		c.Providers = append([]string(nil), t.Providers...)
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

func (s *Store) DeleteTranscript(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.transcripts, id)
	delete(s.trInter, id)
	return nil
}

func (s *Store) ListTranscriptInteractions(_ context.Context, transcriptID string) ([]*storage.TranscriptInteraction, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src, ok := s.trInter[transcriptID]
	if !ok {
		return nil, nil
	}
	out := make([]*storage.TranscriptInteraction, 0, len(src))
	for _, ti := range src {
		c := *ti
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })
	return out, nil
}

func (s *Store) CreateSession(_ context.Context, sess *storage.ReplaySession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := *sess
	s.sessions[sess.ID] = &c
	return nil
}

func (s *Store) GetSession(_ context.Context, id string) (*storage.ReplaySession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.sessions[id]
	if !ok {
		return nil, storage.ErrNotFound
	}
	c := *sess
	return &c, nil
}

func (s *Store) ListSessions(_ context.Context, transcriptID string) ([]*storage.ReplaySession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*storage.ReplaySession
	for _, sess := range s.sessions {
		if transcriptID != "" && sess.TranscriptID != transcriptID {
			continue
		}
		c := *sess
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

func (s *Store) UpdateSession(_ context.Context, sess *storage.ReplaySession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[sess.ID]; !ok {
		return storage.ErrNotFound
	}
	c := *sess
	s.sessions[sess.ID] = &c
	return nil
}

func (s *Store) CompareAndSwapCursor(_ context.Context, sessionID string, expect, next int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[sessionID]
	if !ok {
		return false, storage.ErrNotFound
	}
	if sess.Cursor != expect {
		return false, nil
	}
	sess.Cursor = next
	sess.UpdatedAt = now()
	return true, nil
}

func (s *Store) CreateExecution(_ context.Context, e *storage.ReplayExecution) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := *e
	s.executions[e.SessionID] = append(s.executions[e.SessionID], &c)
	return nil
}

func (s *Store) UpdateExecution(_ context.Context, e *storage.ReplayExecution) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.executions[e.SessionID]
	for i, cur := range list {
		if cur.ID == e.ID {
			c := *e
			list[i] = &c
			return nil
		}
	}
	return storage.ErrNotFound
}

func (s *Store) ListExecutions(_ context.Context, sessionID string) ([]*storage.ReplayExecution, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.executions[sessionID]
	out := make([]*storage.ReplayExecution, 0, len(src))
	for _, e := range src {
		c := *e
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt < out[j].StartedAt })
	return out, nil
}

var _ storage.Store = (*Store)(nil)
