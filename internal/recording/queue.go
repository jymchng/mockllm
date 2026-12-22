package recording

import (
	"context"
	"fmt"

	"github.com/mockllm/mockllm/internal/observability"
	"github.com/mockllm/mockllm/internal/storage"
)

// persistTask is one asynchronously persisted captured interaction.
type persistTask struct {
	recID    string
	settings CaptureSettings
	in       *storage.RecordedInteraction
}

// enqueue offers a task to the bounded persistence queue. When the queue is
// full or the service is shutting down, the task is dropped observably
// (log + metrics + recording capture-error counter) per the configured
// continue_on_capture_error policy.
func (s *Service) enqueue(t *persistTask) {
	s.qMu.Lock()
	defer s.qMu.Unlock()
	if s.closed {
		s.captureFailure(t.recID, "recording service is shutting down")
		return
	}
	select {
	case s.queue <- t:
	default:
		s.captureFailure(t.recID, "recording persistence queue is full")
	}
}

func (s *Service) captureFailure(recID, reason string) {
	s.log.Warn("recording capture failure", "recording_id", recID, "reason", reason)
	s.metrics.Add(observability.MetricRecordingCaptureErrors, 1, nil)
	if act := s.lookupActive(recID); act != nil {
		act.captureErrors.Add(1)
	}
}

// worker drains the persistence queue.
func (s *Service) worker() {
	defer close(s.workerDone)
	for t := range s.queue {
		s.persist(t)
	}
}

func (s *Service) persist(t *persistTask) {
	ctx := context.Background()
	persistErr := s.persistOne(ctx, t)
	if persistErr == nil {
		s.metrics.Add(observability.MetricRecordedInteractions, 1, nil)
	}
	s.log.Debug("interaction persisted", "recording_id", t.in.RecordingID, "sequence", t.in.Sequence, "error", persistErr)
	if act := s.lookupActive(t.in.RecordingID); act != nil {
		act.markPersisted(t.in.Sequence)
	}
	if persistErr != nil {
		s.log.Error("recording persistence failed",
			"recording_id", t.in.RecordingID, "interaction_id", t.in.ID, "error", persistErr)
		s.metrics.Add(observability.MetricStorageErrors, 1, nil)
		s.metrics.Add(observability.MetricRecordingCaptureErrors, 1, nil)
		if act := s.lookupActive(t.in.RecordingID); act != nil {
			act.captureErrors.Add(1)
		}
		// Strict policy: never claim a recording is complete when capture
		// persistence could not be guaranteed (PRD section 10.6).
		if !t.settings.ContinueOnCaptureError {
			if rec, gerr := s.store.GetRecording(ctx, t.in.RecordingID); gerr == nil {
				note := fmt.Sprintf("capture persistence failed: %s", persistErr.Error())
				if rec.Error != "" {
					rec.Error = rec.Error + "; " + note
				} else {
					rec.Error = note
				}
				rec.Status = StatusFailed
				rec.UpdatedAt = storage.NowUTC()
				_ = s.store.UpdateRecording(ctx, rec)
				s.unregister(t.in.RecordingID)
			}
		}
		return
	}
}

func (s *Service) persistOne(ctx context.Context, t *persistTask) error {
	in := t.in
	if len(in.RequestBody) > 0 && in.RequestBodyRef != "" {
		if err := s.blobs.Put(ctx, in.RequestBodyRef, in.RequestBody); err != nil {
			return fmt.Errorf("put request blob: %w", err)
		}
	}
	if len(in.ResponseBody) > 0 && in.ResponseBodyRef != "" {
		if err := s.blobs.Put(ctx, in.ResponseBodyRef, in.ResponseBody); err != nil {
			return fmt.Errorf("put response blob: %w", err)
		}
	}
	for _, ev := range in.Events {
		ev.InteractionID = in.ID
		if len(ev.RawData) > 0 && ev.RawDataRef != "" {
			if err := s.blobs.Put(ctx, ev.RawDataRef, ev.RawData); err != nil {
				return fmt.Errorf("put stream event blob: %w", err)
			}
		}
	}
	if err := s.store.CreateInteraction(ctx, in); err != nil {
		return fmt.Errorf("insert interaction: %w", err)
	}
	if len(in.Events) > 0 {
		if err := s.store.CreateStreamEvents(ctx, in.ID, in.Events); err != nil {
			return fmt.Errorf("insert stream events: %w", err)
		}
	}
	return nil
}

// Shutdown drains the persistence queue within the context deadline.
func (s *Service) Shutdown(ctx context.Context) error {
	s.qMu.Lock()
	if s.closed {
		s.qMu.Unlock()
		return nil
	}
	s.closed = true
	close(s.queue)
	s.qMu.Unlock()
	select {
	case <-s.workerDone:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("recording persistence drain timed out: %w", ctx.Err())
	}
}
