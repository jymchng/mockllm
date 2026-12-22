package transcript

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/mockllm/mockllm/internal/apierrors"
	"github.com/mockllm/mockllm/internal/config"
	"github.com/mockllm/mockllm/internal/ids"
	"github.com/mockllm/mockllm/internal/matchutil"
	"github.com/mockllm/mockllm/internal/observability"
	"github.com/mockllm/mockllm/internal/storage"
)

// Service owns transcript registration, lookup, caching, and compilation.
type Service struct {
	cfg        *config.Config
	log        *slog.Logger
	metrics    *observability.Metrics
	store      storage.Store
	blobs      storage.BlobStore
	normalizer *matchutil.Normalizer

	mu    sync.Mutex
	cache map[string]*Loaded
}

// NewService builds the transcript service. The normalizer used here is the
// strict (builtin-exclusions-only) one: normalized-mode matching applies
// configured extras on top at match time.
func NewService(cfg *config.Config, log *slog.Logger, metrics *observability.Metrics,
	store storage.Store, blobs storage.BlobStore) *Service {
	return &Service{
		cfg:        cfg,
		log:        log,
		metrics:    metrics,
		store:      store,
		blobs:      blobs,
		normalizer: matchutil.NewNormalizer(nil, nil),
		cache:      map[string]*Loaded{},
	}
}

// Loaded is a fully resolved transcript ready for replay matching.
type Loaded struct {
	Meta             *storage.Transcript
	Canon            *Canonical
	Interactions     []CanonicalInteraction
	HashesStrict     map[int64]string
	HashesNormalized map[int64]string
	Models           map[string][]string
}

func (s *Service) hash(c *Canonical) (string, error) {
	SortInteractions(c.Interactions)
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return matchutil.HashBytes(b), nil
}

// Register validates and persists a canonical transcript. Registration is
// immutable: re-registering the same content is idempotent, different
// content under an existing ID is rejected (PRD section 12.3).
func (s *Service) Register(ctx context.Context, c *Canonical) (*storage.Transcript, *apierrors.Error) {
	if c == nil {
		return nil, apierrors.BadRequest(apierrors.CodeTranscriptInvalid, "transcript body is required")
	}
	if c.ID == "" {
		c.ID = ids.NewTranscript()
	}
	if c.CreatedAt == "" {
		c.CreatedAt = storage.NowUTC()
	}
	if c.Version == "" {
		c.Version = CanonicalVersion
	}
	SortInteractions(c.Interactions)
	if aerr := Validate(c); aerr != nil {
		return nil, aerr
	}
	hash, herr := s.hash(c)
	if herr != nil {
		return nil, apierrors.Internal(apierrors.CodeInternal, "hash transcript: %v", herr)
	}

	if existing, err := s.store.GetTranscript(ctx, c.ID); err == nil {
		if existing.ContentHash == hash {
			return existing, nil // idempotent re-registration
		}
		return nil, apierrors.Conflict(apierrors.CodeTranscriptExists,
			"transcript %s is immutable and already exists with different content; use import with a new ID", c.ID)
	}
	if c.SourceRecordingID != "" {
		if existing, err := s.store.GetTranscriptBySourceHash(ctx, c.SourceRecordingID, hash); err == nil {
			return existing, nil // compiling the same recording twice
		}
	}

	replayable, reasons := Replayability(c)
	providers := distinctProviders(c.Interactions)

	meta := &storage.Transcript{
		ID:                c.ID,
		TenantID:          s.cfg.Tenant,
		Name:              c.Name,
		Version:           1,
		SourceRecordingID: c.SourceRecordingID,
		ContentHash:       hash,
		Status:            StatusReady,
		Replayable:        replayable,
		InteractionCount:  int64(len(c.Interactions)),
		Providers:         providers,
		CreatedAt:         c.CreatedAt,
	}

	rows := make([]*storage.TranscriptInteraction, 0, len(c.Interactions))
	now := storage.NowUTC()
	for i := range c.Interactions {
		in := &c.Interactions[i]
		// Row IDs are always fresh: importing a transcript with a new
		// transcript ID must never collide with existing interaction rows.
		// The canonical interaction ID is preserved inside the document.
		id := ids.NewInteraction()
		reqMap := matchutil.CanonicalRequestMap(in.Provider, in.Method, in.Path,
			matchutil.CanonicalQuery(in.Query), s.normalizer.CanonicalHeaders(in.Request.Headers), in.Request.Body)
		reqJSON, err := json.Marshal(reqMap)
		if err != nil {
			return nil, apierrors.Unprocessable(apierrors.CodeTranscriptInvalid,
				"interaction %d: request is not JSON-encodable: %v", in.Sequence, err)
		}
		reqHash, err := s.normalizer.Hash(reqMap)
		if err != nil {
			return nil, apierrors.Unprocessable(apierrors.CodeTranscriptInvalid,
				"interaction %d: cannot hash request: %v", in.Sequence, err)
		}
		rows = append(rows, &storage.TranscriptInteraction{
			ID:                    id,
			TranscriptID:          c.ID,
			Sequence:              in.Sequence,
			RecordedInteractionID: in.RecordedInteractionID,
			Provider:              in.Provider,
			Method:                in.Method,
			Path:                  in.Path,
			Query:                 in.Query,
			RequestJSON:           string(reqJSON),
			RequestHash:           reqHash,
			ResponseStatus:        in.Response.Status,
			IsStreaming:           in.Streaming,
			CreatedAt:             now,
		})
	}

	canonBytes, err := json.Marshal(c)
	if err != nil {
		return nil, apierrors.Internal(apierrors.CodeInternal, "marshal transcript: %v", err)
	}
	if err := s.blobs.Put(ctx, storage.TranscriptCanonicalKey(c.ID), canonBytes); err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "store transcript document: %v", err)
	}
	if err := s.store.CreateTranscript(ctx, meta, rows); err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "persist transcript: %v", err)
	}

	s.metrics.Add(observability.MetricTranscriptsTotal, 1, nil)
	loaded := s.buildLoaded(meta, c)
	s.mu.Lock()
	s.cache[c.ID] = loaded
	s.mu.Unlock()

	if !replayable {
		s.log.Warn("transcript registered but not fully replayable",
			"transcript_id", c.ID, "reasons", strings.Join(reasons, "; "))
	}
	return meta, nil
}

func distinctProviders(ints []CanonicalInteraction) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ints))
	for i := range ints {
		p := strings.ToLower(ints[i].Provider)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Service) buildLoaded(meta *storage.Transcript, c *Canonical) *Loaded {
	ints := append([]CanonicalInteraction(nil), c.Interactions...)
	SortInteractions(ints)
	strict := map[int64]string{}
	normalized := map[int64]string{}
	models := map[string][]string{}
	seen := map[string]map[string]bool{}
	for i := range ints {
		in := &ints[i]
		reqMap := matchutil.CanonicalRequestMap(in.Provider, in.Method, in.Path,
			matchutil.CanonicalQuery(in.Query), s.normalizer.CanonicalHeaders(in.Request.Headers), in.Request.Body)
		if h, err := s.normalizer.Hash(reqMap); err == nil {
			strict[in.Sequence] = h
		}
		if h, err := s.normalizer.Hash(s.normalizer.CanonicalFromStored(reqMap)); err == nil {
			normalized[in.Sequence] = h
		}
		if obj, ok := in.Request.Body.(map[string]any); ok {
			if model, ok := obj["model"].(string); ok && model != "" {
				p := strings.ToLower(in.Provider)
				if seen[p] == nil {
					seen[p] = map[string]bool{}
				}
				if !seen[p][model] {
					seen[p][model] = true
					models[p] = append(models[p], model)
				}
			}
		}
	}
	for p := range models {
		sort.Strings(models[p])
	}
	return &Loaded{
		Meta:             meta,
		Canon:            c,
		Interactions:     ints,
		HashesStrict:     strict,
		HashesNormalized: normalized,
		Models:           models,
	}
}

// Get returns transcript metadata.
func (s *Service) Get(ctx context.Context, id string) (*storage.Transcript, *apierrors.Error) {
	t, err := s.store.GetTranscript(ctx, id)
	if err != nil {
		return nil, apierrors.NotFound(apierrors.CodeTranscriptNotFound, "transcript %s not found", id)
	}
	return t, nil
}

// List returns all transcript metadata rows.
func (s *Service) List(ctx context.Context) ([]*storage.Transcript, *apierrors.Error) {
	ts, err := s.store.ListTranscripts(ctx)
	if err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "list transcripts: %v", err)
	}
	return ts, nil
}

// Delete removes a transcript, its canonical document, and interaction rows.
func (s *Service) Delete(ctx context.Context, id string) *apierrors.Error {
	if _, aerr := s.Get(ctx, id); aerr != nil {
		return aerr
	}
	if err := s.store.DeleteTranscript(ctx, id); err != nil {
		return apierrors.Internal(apierrors.CodeStorageError, "delete transcript: %v", err)
	}
	if err := s.blobs.DeletePrefix(ctx, "tr/"+id+"/"); err != nil {
		return apierrors.Internal(apierrors.CodeStorageError, "delete transcript blobs: %v", err)
	}
	s.mu.Lock()
	delete(s.cache, id)
	s.mu.Unlock()
	return nil
}

// Load resolves and caches the full transcript for replay matching.
func (s *Service) Load(ctx context.Context, id string) (*Loaded, *apierrors.Error) {
	s.mu.Lock()
	loaded, ok := s.cache[id]
	s.mu.Unlock()
	if ok {
		return loaded, nil
	}
	meta, aerr := s.Get(ctx, id)
	if aerr != nil {
		return nil, aerr
	}
	raw, err := s.blobs.Get(ctx, storage.TranscriptCanonicalKey(id))
	if err != nil {
		return nil, apierrors.Unprocessable(apierrors.CodeTranscriptInvalid,
			"transcript %s canonical document is missing", id)
	}
	var c Canonical
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, apierrors.Unprocessable(apierrors.CodeTranscriptInvalid,
			"transcript %s is corrupt: %v", id, err)
	}
	loaded = s.buildLoaded(meta, &c)
	s.mu.Lock()
	s.cache[id] = loaded
	s.mu.Unlock()
	return loaded, nil
}

// MetaOf converts a storage row into the exported metadata shape.
func MetaOf(t *storage.Transcript) *Meta {
	return &Meta{
		ID:                t.ID,
		Name:              t.Name,
		Version:           t.Version,
		ContentHash:       t.ContentHash,
		Status:            t.Status,
		Replayable:        t.Replayable,
		InteractionCount:  t.InteractionCount,
		Providers:         t.Providers,
		SourceRecordingID: t.SourceRecordingID,
		CreatedAt:         t.CreatedAt,
	}
}

// CompileOptions controls compilation from a recording.
type CompileOptions struct {
	Name                  string
	IncludeStreaming      bool
	IncludeErrors         bool
	ValidateReplayability bool
}

// CompileFromRecording builds a canonical transcript from a stopped
// recording's interactions (PRD section 12.1) and registers it.
func (s *Service) CompileFromRecording(ctx context.Context, rec *storage.Recording,
	ints []*storage.RecordedInteraction, opts CompileOptions) (*storage.Transcript, *apierrors.Error) {
	c := &Canonical{
		Version:           CanonicalVersion,
		Name:              opts.Name,
		CreatedAt:         storage.NowUTC(),
		SourceRecordingID: rec.ID,
		Interactions:      []CanonicalInteraction{},
	}
	redacted := false
	for _, in := range ints {
		if in.Error != "" && !opts.IncludeErrors {
			continue
		}
		if in.IsStreaming && !opts.IncludeStreaming {
			continue
		}
		ci := CanonicalInteraction{
			ID:                    in.ID,
			Sequence:              in.Sequence,
			Provider:              in.Provider,
			Method:                in.Method,
			Path:                  in.Path,
			Query:                 in.Query,
			RecordedInteractionID: in.ID,
			Streaming:             in.IsStreaming,
			Error:                 in.Error,
			CaptureStatus:         in.CaptureStatus,
			Timing:                &CanonicalTiming{DurationMs: in.DurationMs},
		}
		ci.Request = CanonicalRequest{
			Headers: decodeHeadersMap(in.RequestHeaders),
			Body:    matchutil.CanonicalBody(in.RequestBody),
		}
		ci.Response = CanonicalResponse{
			Status:  in.ResponseStatus,
			Headers: decodeHeadersMap(in.ResponseHeaders),
			Body:    matchutil.CanonicalBody(in.ResponseBody),
			BodyRaw: in.ResponseBody,
		}
		for _, ev := range in.Events {
			ce := CanonicalEvent{
				Sequence:          ev.Sequence,
				TimestampOffsetMs: ev.TimestampOffsetMs,
				EventType:         ev.EventType,
				RawData:           string(ev.RawData),
			}
			if ev.ParsedData != "" {
				var parsed any
				if json.Unmarshal([]byte(ev.ParsedData), &parsed) == nil {
					ce.ParsedData = parsed
				} else {
					ce.ParsedData = ev.ParsedData
				}
			}
			ci.Events = append(ci.Events, ce)
		}
		if in.CaptureStatus == "redacted" {
			redacted = true
		}
		c.Interactions = append(c.Interactions, ci)
	}
	c.Redacted = redacted
	if !opts.ValidateReplayability {
		// Validation of replayability is informational; registration always
		// computes it. Kept as an option for API compatibility.
		_ = opts.ValidateReplayability
	}
	return s.Register(ctx, c)
}

func decodeHeadersMap(b []byte) map[string][]string {
	out := map[string][]string{}
	if len(b) == 0 {
		return out
	}
	_ = json.Unmarshal(b, &out)
	return out
}
