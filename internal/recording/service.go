package recording

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/go-playground/validator/v10"

	"github.com/jymchng/mockllm/internal/apierrors"
	"github.com/jymchng/mockllm/internal/config"
	"github.com/jymchng/mockllm/internal/ids"
	"github.com/jymchng/mockllm/internal/observability"
	"github.com/jymchng/mockllm/internal/redact"
	"github.com/jymchng/mockllm/internal/storage"
)

var validate = validator.New()

// Service owns recording session lifecycle and capture persistence.
type Service struct {
	cfg      *config.Config
	log      *slog.Logger
	metrics  *observability.Metrics
	tracer   *observability.Tracer
	store    storage.Store
	blobs    storage.BlobStore
	redactor *redact.Redactor

	regMu  sync.RWMutex
	active map[string]*active

	qMu        sync.Mutex
	closed     bool
	queue      chan *persistTask
	workerDone chan struct{}
}

// NewService builds the recording service.
func NewService(cfg *config.Config, log *slog.Logger, metrics *observability.Metrics,
	tracer *observability.Tracer, store storage.Store, blobs storage.BlobStore) *Service {
	queueSize := cfg.Recording.QueueSize
	if queueSize < 1 {
		queueSize = 1
	}
	return &Service{
		cfg:        cfg,
		log:        log,
		metrics:    metrics,
		tracer:     tracer,
		store:      store,
		blobs:      blobs,
		redactor:   redact.New(cfg.Security.RedactHeaders, cfg.Security.RedactJSONPaths),
		active:     map[string]*active{},
		queue:      make(chan *persistTask, queueSize),
		workerDone: make(chan struct{}),
	}
}

// Start launches the asynchronous persistence worker.
func (s *Service) Start() { go s.worker() }

func (s *Service) lookupActive(id string) *active {
	s.regMu.RLock()
	defer s.regMu.RUnlock()
	return s.active[id]
}

func (s *Service) register(id string, act *active) {
	s.regMu.Lock()
	defer s.regMu.Unlock()
	s.active[id] = act
	s.metrics.Set(observability.MetricRecordingsActive, float64(len(s.active)), nil)
}

func (s *Service) unregister(id string) {
	s.regMu.Lock()
	defer s.regMu.Unlock()
	delete(s.active, id)
	s.metrics.Set(observability.MetricRecordingsActive, float64(len(s.active)), nil)
}

func (s *Service) resolveSettings(req *CreateRequest) CaptureSettings {
	c := s.cfg.Recording
	st := CaptureSettings{
		Requests:               c.CaptureRequests,
		Responses:              c.CaptureResponses,
		Headers:                c.CaptureHeaders,
		Streaming:              c.CaptureStreaming,
		Timing:                 c.CaptureTiming,
		ContinueOnCaptureError: c.ContinueOnCaptureError,
		MaxBodySize:            c.MaxBodySize,
	}
	if req != nil {
		if req.Capture != nil {
			if req.Capture.Requests != nil {
				st.Requests = *req.Capture.Requests
			}
			if req.Capture.Responses != nil {
				st.Responses = *req.Capture.Responses
			}
			if req.Capture.Headers != nil {
				st.Headers = *req.Capture.Headers
			}
			if req.Capture.Streaming != nil {
				st.Streaming = *req.Capture.Streaming
			}
			if req.Capture.Timing != nil {
				st.Timing = *req.Capture.Timing
			}
		}
		if req.Configuration != nil {
			if req.Configuration.ContinueOnCaptureError != nil {
				st.ContinueOnCaptureError = *req.Configuration.ContinueOnCaptureError
			}
			if req.Configuration.MaxBodySize != nil && *req.Configuration.MaxBodySize > 0 {
				st.MaxBodySize = *req.Configuration.MaxBodySize
			}
		}
	}
	return st
}

func settingsToMap(st CaptureSettings) map[string]any {
	return map[string]any{
		"capture": map[string]any{
			"requests":  st.Requests,
			"responses": st.Responses,
			"headers":   st.Headers,
			"streaming": st.Streaming,
			"timing":    st.Timing,
		},
		"continue_on_capture_error": st.ContinueOnCaptureError,
		"max_body_size":             st.MaxBodySize,
	}
}

// Create starts a new recording session (PRD section 10.2).
func (s *Service) Create(ctx context.Context, req *CreateRequest) (*DTO, *apierrors.Error) {
	if err := validate.Struct(req); err != nil {
		return nil, apierrors.BadRequest(apierrors.CodeValidation, "invalid recording request: %v", err)
	}
	providers := req.Providers
	if len(providers) == 0 {
		providers = []string{"openai", "anthropic"}
	}
	for _, p := range providers {
		if _, ok := s.cfg.Providers[p]; !ok {
			return nil, apierrors.BadRequest(apierrors.CodeBadRequest, "unknown provider %q (configured: %v)", p, providerNames(s.cfg))
		}
	}
	settings := s.resolveSettings(req)
	now := storage.NowUTC()
	rec := &storage.Recording{
		ID:            ids.NewRecording(),
		TenantID:      s.cfg.Tenant,
		Name:          req.Name,
		Status:        StatusActive,
		Providers:     providers,
		Configuration: settingsToMap(settings),
		StartedAt:     now,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := s.store.CreateRecording(ctx, rec); err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "persist recording: %v", err)
	}
	s.register(rec.ID, &active{rec: rec, settings: settings})
	return s.toDTO(rec, 0, 0), nil
}

func providerNames(cfg *config.Config) []string {
	names := make([]string, 0, len(cfg.Providers))
	for p := range cfg.Providers {
		names = append(names, p)
	}
	return names
}

// Get returns one recording DTO.
func (s *Service) Get(ctx context.Context, id string) (*DTO, *apierrors.Error) {
	rec, err := s.store.GetRecording(ctx, id)
	if err != nil {
		return nil, apierrors.NotFound(apierrors.CodeNotFound, "recording %s not found", id)
	}
	count := int64(0)
	if ints, lerr := s.store.ListInteractions(ctx, id); lerr == nil {
		count = int64(len(ints))
	}
	var capErrs int64
	if act := s.lookupActive(id); act != nil {
		capErrs = act.captureErrors.Load()
	}
	return s.toDTO(rec, count, capErrs), nil
}

// List returns all recording DTOs.
func (s *Service) List(ctx context.Context) ([]*DTO, *apierrors.Error) {
	recs, err := s.store.ListRecordings(ctx, storage.RecordingFilter{})
	if err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "list recordings: %v", err)
	}
	out := make([]*DTO, 0, len(recs))
	for _, rec := range recs {
		count := int64(0)
		if ints, lerr := s.store.ListInteractions(ctx, rec.ID); lerr == nil {
			count = int64(len(ints))
		}
		var capErrs int64
		if act := s.lookupActive(rec.ID); act != nil {
			capErrs = act.captureErrors.Load()
		}
		out = append(out, s.toDTO(rec, count, capErrs))
	}
	return out, nil
}

func (s *Service) toDTO(rec *storage.Recording, count, capErrs int64) *DTO {
	urls := map[string]string{}
	for _, p := range rec.Providers {
		switch p {
		case "openai":
			urls[p] = "/record/" + rec.ID + "/openai/v1"
		case "anthropic":
			urls[p] = "/record/" + rec.ID + "/anthropic"
		default:
			urls[p] = "/record/" + rec.ID + "/" + p
		}
	}
	return &DTO{
		RecordingID:      rec.ID,
		Name:             rec.Name,
		Status:           rec.Status,
		TenantID:         rec.TenantID,
		Providers:        rec.Providers,
		CreatedAt:        rec.CreatedAt,
		StartedAt:        rec.StartedAt,
		StoppedAt:        rec.StoppedAt,
		InteractionCount: count,
		CaptureErrors:    capErrs,
		Error:            rec.Error,
		ProxyURLs:        urls,
		Configuration:    rec.Configuration,
	}
}

// getRecording loads a recording or maps the error.
func (s *Service) getRecording(ctx context.Context, id string) (*storage.Recording, *apierrors.Error) {
	rec, err := s.store.GetRecording(ctx, id)
	if err != nil {
		return nil, apierrors.NotFound(apierrors.CodeNotFound, "recording %s not found", id)
	}
	return rec, nil
}

// waitForPersisted blocks until the recording's persisted sequence reaches
// target, or the deadline passes. This makes stop/compile observe a
// consistent snapshot of every captured interaction.
func (s *Service) waitForPersisted(recID string, target int64, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		act := s.lookupActive(recID)
		if act == nil || act.PersistedSequences() >= target {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.log.Warn("recording persistence drain timed out", "recording_id", recID, "target", target)
}

// Stop finishes capture for a recording (PRD section 10.1). It waits for
// all assigned arrival sequences to be persisted so stop/compile observe a
// consistent state.
func (s *Service) Stop(ctx context.Context, id string) (*DTO, *apierrors.Error) {
	rec, aerr := s.getRecording(ctx, id)
	if aerr != nil {
		return nil, aerr
	}
	if !CanTransition(rec.Status, StatusStopping) {
		return nil, errInvalidTransition(rec.Status, StatusStopped)
	}
	if act := s.lookupActive(id); act != nil {
		s.waitForPersisted(id, act.AssignedSequences(), 10*time.Second)
		if n := act.captureErrors.Load(); n > 0 {
			note := fmt.Sprintf("capture_errors=%d", n)
			if rec.Error != "" {
				rec.Error = rec.Error + "; " + note
			} else {
				rec.Error = note
			}
		}
	}
	rec.Status = StatusStopped
	rec.StoppedAt = storage.NowUTC()
	rec.UpdatedAt = storage.NowUTC()
	if err := s.store.UpdateRecording(ctx, rec); err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "stop recording: %v", err)
	}
	s.unregister(id)
	return s.Get(ctx, id)
}

// Pause suspends capture while continuing to forward traffic.
func (s *Service) Pause(ctx context.Context, id string) (*DTO, *apierrors.Error) {
	rec, aerr := s.getRecording(ctx, id)
	if aerr != nil {
		return nil, aerr
	}
	if !CanTransition(rec.Status, StatusPaused) {
		return nil, errInvalidTransition(rec.Status, StatusPaused)
	}
	rec.Status = StatusPaused
	rec.UpdatedAt = storage.NowUTC()
	if err := s.store.UpdateRecording(ctx, rec); err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "pause recording: %v", err)
	}
	if act := s.lookupActive(id); act != nil {
		act.rec.Status = StatusPaused
	}
	return s.Get(ctx, id)
}

// Resume resumes capture on a paused recording.
func (s *Service) Resume(ctx context.Context, id string) (*DTO, *apierrors.Error) {
	rec, aerr := s.getRecording(ctx, id)
	if aerr != nil {
		return nil, aerr
	}
	if !CanTransition(rec.Status, StatusActive) {
		return nil, errInvalidTransition(rec.Status, StatusActive)
	}
	rec.Status = StatusActive
	rec.UpdatedAt = storage.NowUTC()
	if err := s.store.UpdateRecording(ctx, rec); err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "resume recording: %v", err)
	}
	if act := s.lookupActive(id); act != nil {
		act.rec.Status = StatusActive
	}
	return s.Get(ctx, id)
}

// Delete removes a recording, its interactions, stream events, and blobs.
func (s *Service) Delete(ctx context.Context, id string) *apierrors.Error {
	rec, aerr := s.getRecording(ctx, id)
	if aerr != nil {
		return aerr
	}
	if !CanTransition(rec.Status, StatusDeleted) {
		return errInvalidTransition(rec.Status, StatusDeleted)
	}
	if err := s.store.DeleteRecording(ctx, id); err != nil {
		return apierrors.Internal(apierrors.CodeStorageError, "delete recording: %v", err)
	}
	if err := s.blobs.DeletePrefix(ctx, "rec/"+id+"/"); err != nil {
		return apierrors.Internal(apierrors.CodeStorageError, "delete recording blobs: %v", err)
	}
	s.unregister(id)
	return nil
}

// ActiveRecording validates that a recording session can accept proxied
// traffic. Stopped recordings cannot accept new interactions (PRD 18).
func (s *Service) ActiveRecording(ctx context.Context, id string) (*active, *apierrors.Error) {
	if act := s.lookupActive(id); act != nil {
		return act, nil
	}
	rec, err := s.store.GetRecording(ctx, id)
	if err != nil {
		return nil, apierrors.NotFound(apierrors.CodeNotFound, "recording %s not found", id)
	}
	switch rec.Status {
	case StatusStopped, StatusCompiled, StatusCompiling:
		return nil, apierrors.Conflict(apierrors.CodeRecordingStopped,
			"recording %s has stopped and cannot accept new interactions", id)
	case StatusFailed:
		return nil, apierrors.Conflict(apierrors.CodeRecordingNotActive,
			"recording %s failed and cannot accept new interactions", id)
	default:
		return nil, apierrors.Conflict(apierrors.CodeRecordingNotActive,
			"recording %s is %s and cannot accept new interactions", id, rec.Status)
	}
}

// LoadWithInteractions loads a recording with bodies and stream events
// resolved from blob storage (used by compile and export).
func (s *Service) LoadWithInteractions(ctx context.Context, id string) (*storage.Recording, []*storage.RecordedInteraction, *apierrors.Error) {
	rec, aerr := s.getRecording(ctx, id)
	if aerr != nil {
		return nil, nil, aerr
	}
	ints, err := s.store.ListInteractions(ctx, id)
	if err != nil {
		return nil, nil, apierrors.Internal(apierrors.CodeStorageError, "list interactions: %v", err)
	}
	for _, in := range ints {
		if in.RequestBodyRef != "" {
			if body, gerr := s.blobs.Get(ctx, in.RequestBodyRef); gerr == nil {
				in.RequestBody = body
			}
		}
		if in.ResponseBodyRef != "" {
			if body, gerr := s.blobs.Get(ctx, in.ResponseBodyRef); gerr == nil {
				in.ResponseBody = body
			}
		}
		events, serr := s.store.ListStreamEvents(ctx, in.ID)
		if serr != nil {
			return nil, nil, apierrors.Internal(apierrors.CodeStorageError, "list stream events: %v", serr)
		}
		for _, ev := range events {
			if ev.RawDataRef != "" {
				if raw, gerr := s.blobs.Get(ctx, ev.RawDataRef); gerr == nil {
					ev.RawData = raw
				}
			}
		}
		in.Events = events
	}
	return rec, ints, nil
}

// MarkCompiled transitions stopped/incomplete -> compiled after a
// successful compile.
func (s *Service) MarkCompiled(ctx context.Context, id string) *apierrors.Error {
	rec, aerr := s.getRecording(ctx, id)
	if aerr != nil {
		return aerr
	}
	if !CanTransition(rec.Status, StatusCompiled) {
		return errInvalidTransition(rec.Status, StatusCompiled)
	}
	rec.Status = StatusCompiled
	rec.UpdatedAt = storage.NowUTC()
	if err := s.store.UpdateRecording(ctx, rec); err != nil {
		return apierrors.Internal(apierrors.CodeStorageError, "mark compiled: %v", err)
	}
	return nil
}

// MarkFailed marks a recording failed.
func (s *Service) MarkFailed(ctx context.Context, id, reason string) *apierrors.Error {
	rec, aerr := s.getRecording(ctx, id)
	if aerr != nil {
		return aerr
	}
	rec.Status = StatusFailed
	if rec.Error != "" {
		rec.Error = rec.Error + "; " + reason
	} else {
		rec.Error = reason
	}
	rec.UpdatedAt = storage.NowUTC()
	if err := s.store.UpdateRecording(ctx, rec); err != nil {
		return apierrors.Internal(apierrors.CodeStorageError, "mark failed: %v", err)
	}
	s.unregister(id)
	return nil
}
