package replay

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jymchng/mockllm/internal/apierrors"
	"github.com/jymchng/mockllm/internal/config"
	"github.com/jymchng/mockllm/internal/ids"
	"github.com/jymchng/mockllm/internal/matchutil"
	"github.com/jymchng/mockllm/internal/observability"
	"github.com/jymchng/mockllm/internal/storage"
	"github.com/jymchng/mockllm/internal/transcript"
)

// Service is the deterministic replay engine.
type Service struct {
	cfg     *config.Config
	log     *slog.Logger
	metrics *observability.Metrics
	tracer  *observability.Tracer
	store   storage.Store
	clients map[string]*http.Client
	trSvc   *transcript.Service

	nStrict *matchutil.Normalizer
	nNorm   *matchutil.Normalizer
}

// NewService builds the replay service.
func NewService(cfg *config.Config, log *slog.Logger, metrics *observability.Metrics,
	tracer *observability.Tracer, store storage.Store, clients map[string]*http.Client,
	trSvc *transcript.Service) *Service {
	return &Service{
		cfg:     cfg,
		log:     log,
		metrics: metrics,
		tracer:  tracer,
		store:   store,
		clients: clients,
		trSvc:   trSvc,
		nStrict: matchutil.NewNormalizer(nil, nil),
		nNorm:   matchutil.NewNormalizer(cfg.Replay.Matching.IgnoredHeaders, cfg.Replay.Matching.IgnoredJSONPaths),
	}
}

// reqContext carries the normalized views of one incoming request.
type reqContext struct {
	provider        string
	relPath         string
	method          string
	query           string
	headers         http.Header
	body            []byte
	canonStrict     map[string]any
	canonNormalized map[string]any
}

// matchResult is the outcome of resolving a replay request.
type matchResult struct {
	loaded   *transcript.Loaded
	sess     *storage.ReplaySession
	inter    *transcript.CanonicalInteraction
	rc       *reqContext
	mode     string
	key      string
	mismatch map[string]any
	aerr     *apierrors.Error
}

// maxAttempts bounds CAS retry loops when concurrent requests race on the
// same session cursor (PRD sections 14.4 and 19.3).
const maxAttempts = 64

func (s *Service) buildRequestContext(provider, relPath string, r *http.Request, body []byte) *reqContext {
	return &reqContext{
		provider:        provider,
		relPath:         relPath,
		method:          r.Method,
		query:           r.URL.RawQuery,
		headers:         r.Header,
		body:            body,
		canonStrict:     s.nStrict.CanonicalRequest(provider, r.Method, relPath, r.URL.RawQuery, r.Header, body),
		canonNormalized: s.nNorm.CanonicalRequest(provider, r.Method, relPath, r.URL.RawQuery, r.Header, body),
	}
}

// matchRequest resolves transcript, session, mode, and the expected
// interaction without consuming the cursor.
func (s *Service) matchRequest(provider, relPath string, r *http.Request) *matchResult {
	ctx := r.Context()

	transcriptID := strings.TrimSpace(r.Header.Get(HeaderTranscriptID))
	if transcriptID == "" {
		return &matchResult{aerr: missingHeaderError()}
	}
	loaded, aerr := s.trSvc.Load(ctx, transcriptID)
	if aerr != nil {
		return &matchResult{aerr: aerr}
	}
	sess, aerr := s.resolveSession(ctx, loaded.Meta.ID, strings.TrimSpace(r.Header.Get(HeaderSessionID)))
	if aerr != nil {
		return &matchResult{aerr: aerr, loaded: loaded}
	}
	mode, aerr := modeFromRequest(strings.TrimSpace(r.Header.Get(HeaderMatchMode)), s.cfg.Replay.DefaultMode)
	if aerr != nil {
		return &matchResult{aerr: aerr, loaded: loaded}
	}

	var body []byte
	if r.Body != nil {
		reader := io.LimitReader(r.Body, s.cfg.Recording.MaxBodySize+1)
		var rerr error
		body, rerr = io.ReadAll(reader)
		if rerr != nil {
			return &matchResult{aerr: apierrors.BadRequest(apierrors.CodeBadRequest, "read request body: %v", rerr), loaded: loaded}
		}
		if int64(len(body)) > s.cfg.Recording.MaxBodySize {
			return &matchResult{aerr: apierrors.BadRequest(apierrors.CodeBodyTooLarge,
				"request body exceeds max_body_size (%d)", s.cfg.Recording.MaxBodySize), loaded: loaded}
		}
		// Make the body re-readable for synthetic endpoints and fallback.
		r.Body = io.NopCloser(bytes.NewReader(body))
	}

	rc := s.buildRequestContext(provider, relPath, r, body)
	res := &matchResult{
		loaded: loaded,
		sess:   sess,
		rc:     rc,
		mode:   mode,
		key:    strings.TrimSpace(r.Header.Get(HeaderInteractionKey)),
	}
	res.inter, res.mismatch = s.matchFromCursor(loaded, sess.Cursor, mode, rc, res.key)
	if res.inter == nil && res.mismatch != nil {
		res.mismatch["session_id"] = sess.ID
		res.mismatch["transcript_id"] = loaded.Meta.ID
	}
	return res
}

// Serve runs the full deterministic replay pipeline for one provider
// request and writes the response.
func (s *Service) Serve(provider, relPath string, w http.ResponseWriter, r *http.Request) {
	if !s.TryServe(provider, relPath, w, r) {
		// No matching interaction: deterministic mismatch, never a silent
		// upstream call (PRD section 14.5, invariant 11).
		res := s.matchRequest(provider, relPath, r)
		if res.aerr != nil {
			writeProviderError(w, r, provider, res.aerr)
			return
		}
		s.handleMismatch(w, r, provider, res)
	}
}

// TryServe executes the replay when a deterministic match exists. It
// returns false when the request resolved but nothing matched, letting
// callers apply endpoint-specific fallbacks (e.g. synthetic model lists).
// Structural errors (missing headers, unknown transcript/session) are
// written to the client and reported as handled.
func (s *Service) TryServe(provider, relPath string, w http.ResponseWriter, r *http.Request) bool {
	res := s.matchRequest(provider, relPath, r)
	if res.aerr != nil {
		writeProviderError(w, r, provider, res.aerr)
		return true
	}
	if res.inter == nil {
		return false
	}
	s.executeMatched(w, r, provider, res)
	return true
}

// executeMatched atomically consumes the matched interaction via a
// compare-and-swap cursor advance, records the execution, and writes the
// recorded response. On a lost race the match is retried against the new
// cursor so concurrent requests never consume the same interaction twice.
func (s *Service) executeMatched(w http.ResponseWriter, r *http.Request, provider string, res *matchResult) {
	ctx := r.Context()
	started := time.Now()
	for attempt := 0; attempt < maxAttempts; attempt++ {
		sess, aerr := s.getSession(ctx, res.sess.ID)
		if aerr != nil {
			writeProviderError(w, r, provider, aerr)
			return
		}
		if sess.Status != transcript.SessionStatusActive {
			writeProviderError(w, r, provider, apierrors.Conflict(apierrors.CodeSessionClosed,
				"replay session %s is %s", sess.ID, sess.Status))
			return
		}
		inter, details := s.matchFromCursor(res.loaded, sess.Cursor, res.mode, res.rc, res.key)
		if inter == nil {
			res.sess = sess
			res.mismatch = details
			s.handleMismatch(w, r, provider, res)
			return
		}
		ok, err := s.store.CompareAndSwapCursor(ctx, sess.ID, sess.Cursor, inter.Sequence+1)
		if err != nil {
			writeProviderError(w, r, provider, apierrors.Internal(apierrors.CodeStorageError, "advance cursor: %v", err))
			return
		}
		if !ok {
			continue // lost the race; retry against the advanced cursor
		}

		s.metrics.Add(observability.MetricReplayRequests, 1, map[string]string{"provider": provider, "mode": res.mode})
		reqHash, _ := s.nStrict.Hash(res.rc.canonStrict)
		exec := &storage.ReplayExecution{
			ID:            ids.NewExecution(),
			SessionID:     sess.ID,
			InteractionID: inter.ID,
			RequestHash:   reqHash,
			Status:        "matched",
			StartedAt:     storage.NowUTC(),
		}
		if err := s.store.CreateExecution(ctx, exec); err != nil {
			s.log.Warn("record replay execution failed", "error", err)
		}
		preserve := s.cfg.Replay.PreserveStreamTiming
		if inter.Streaming && inter.Timing == nil {
			preserve = preserve && s.cfg.Recording.CaptureTiming
		}
		speed := parseSpeed(r.Header.Get(HeaderSpeedMultiplier), s.cfg.Replay.DefaultSpeedMultiplier)
		aerr = s.execute(w, inter, preserve, speed)
		exec.CompletedAt = storage.NowUTC()
		if aerr != nil {
			exec.Status = "error"
			exec.MismatchReason = aerr.Message
			_ = s.store.UpdateExecution(ctx, exec)
			writeProviderError(w, r, provider, aerr)
			return
		}
		_ = s.store.UpdateExecution(ctx, exec)
		s.metrics.Observe(observability.MetricReplayDuration, time.Since(started).Seconds(), map[string]string{"provider": provider})
		return
	}
	writeProviderError(w, r, provider, apierrors.Conflict(apierrors.CodeSessionConflict,
		"could not advance replay cursor after %d attempts under concurrency", maxAttempts))
}

// handleMismatch records and renders a replay mismatch. In strict replay
// mode this never triggers an upstream request; explicit hybrid fallback is
// only performed when configured (PRD section 5.3).
func (s *Service) handleMismatch(w http.ResponseWriter, r *http.Request, provider string, res *matchResult) {
	s.metrics.Add(observability.MetricReplayMismatches, 1, map[string]string{"provider": provider})
	details := res.mismatch
	if details == nil {
		details = map[string]any{}
	}
	details["transcript_id"] = res.loaded.Meta.ID
	details["session_id"] = res.sess.ID

	if s.cfg.Replay.FallbackToUpstream {
		if s.forwardFallback(provider, res.rc, w, r) {
			return
		}
	}

	ctx := r.Context()
	reqHash, _ := s.nStrict.Hash(res.rc.canonStrict)
	exec := &storage.ReplayExecution{
		ID:             ids.NewExecution(),
		SessionID:      res.sess.ID,
		RequestHash:    reqHash,
		Status:         "mismatch",
		StartedAt:      storage.NowUTC(),
		CompletedAt:    storage.NowUTC(),
		MismatchReason: "no matching interaction from cursor",
	}
	_ = s.store.CreateExecution(ctx, exec)

	s.log.Warn("replay mismatch",
		"transcript_id", res.loaded.Meta.ID,
		"session_id", res.sess.ID,
		"provider", provider,
		"expected_sequence", details["expected_sequence"],
		"request_id", requestID(r))
	writeProviderError(w, r, provider, mismatchError(details))
}

// forwardFallback proxies the unmatched request upstream when hybrid mode
// is enabled. Every fallback is explicitly identified (PRD section 5.3).
func (s *Service) forwardFallback(provider string, rc *reqContext, w http.ResponseWriter, r *http.Request) bool {
	client, ok := s.clients[provider]
	if !ok {
		return false
	}
	pc, ok := s.cfg.Providers[provider]
	if !ok {
		return false
	}
	upstream := strings.TrimSuffix(pc.BaseURL, "/") + rc.relPath
	if rc.query != "" {
		upstream += "?" + rc.query
	}
	s.log.Warn("replay fallback: forwarding unmatched request upstream (hybrid mode enabled)",
		"provider", provider, "path", rc.relPath, "request_id", requestID(r))

	req, err := http.NewRequestWithContext(r.Context(), rc.method, upstream, bytes.NewReader(rc.body))
	if err != nil {
		return false
	}
	for k, vals := range rc.headers {
		lk := strings.ToLower(k)
		if matchutil.IsControlHeader(lk) || isHopByHop(lk) || lk == "host" || lk == "content-length" {
			continue
		}
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		writeProviderError(w, r, provider, apierrors.New(http.StatusBadGateway, apierrors.CodeUpstreamError,
			"fallback upstream request failed: "+err.Error()))
		return true
	}
	defer resp.Body.Close()

	w.Header().Set(HeaderFallback, "true")
	for k, vals := range resp.Header {
		lk := strings.ToLower(k)
		if isHopByHop(lk) || lk == "content-length" {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				break
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}
	return true
}

// SyntheticModels returns a deterministic model list derived from the
// transcript interactions when the models endpoint was not recorded. The
// response is marked with X-Mock-Synthetic.
func (s *Service) SyntheticModels(provider string, r *http.Request) ([]byte, *apierrors.Error) {
	ctx := r.Context()
	transcriptID := strings.TrimSpace(r.Header.Get(HeaderTranscriptID))
	if transcriptID == "" {
		return nil, missingHeaderError()
	}
	loaded, aerr := s.trSvc.Load(ctx, transcriptID)
	if aerr != nil {
		return nil, aerr
	}
	models := loaded.Models[strings.ToLower(provider)]
	wrapper := func(items []map[string]any) ([]byte, error) { return json.Marshal(items) }
	switch strings.ToLower(provider) {
	case "anthropic":
		data := make([]map[string]any, 0, len(models))
		for _, m := range models {
			data = append(data, map[string]any{"id": m, "type": "model", "display_name": m})
		}
		out, err := json.Marshal(map[string]any{"data": data, "has_more": false})
		if err != nil {
			return nil, apierrors.Internal(apierrors.CodeInternal, "marshal models: %v", err)
		}
		return out, nil
	default: // openai
		data := make([]map[string]any, 0, len(models))
		for _, m := range models {
			data = append(data, map[string]any{
				"id": m, "object": "model", "created": int64(0), "owned_by": "mockllm",
			})
		}
		if _, err := wrapper(data); err != nil {
			return nil, apierrors.Internal(apierrors.CodeInternal, "marshal models: %v", err)
		}
		out, err := json.Marshal(map[string]any{"object": "list", "data": data})
		if err != nil {
			return nil, apierrors.Internal(apierrors.CodeInternal, "marshal models: %v", err)
		}
		return out, nil
	}
}

// SyntheticCountTokens returns a deterministic token estimate when the
// count_tokens endpoint was not recorded. Marked with X-Mock-Synthetic.
func (s *Service) SyntheticCountTokens(r *http.Request) ([]byte, *apierrors.Error) {
	trID := strings.TrimSpace(r.Header.Get(HeaderTranscriptID))
	if trID == "" {
		return nil, missingHeaderError()
	}
	var body struct {
		System   any `json:"system"`
		Messages []struct {
			Content any `json:"content"`
		} `json:"messages"`
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, s.cfg.Recording.MaxBodySize+1))
	if int64(len(raw)) > s.cfg.Recording.MaxBodySize {
		return nil, apierrors.BadRequest(apierrors.CodeBodyTooLarge, "request body exceeds max_body_size")
	}
	_ = json.Unmarshal(raw, &body)
	chars := contentChars(body.System)
	for _, m := range body.Messages {
		chars += contentChars(m.Content)
	}
	tokens := int64(math.Ceil(float64(chars) / 4.0))
	out, err := json.Marshal(map[string]any{"input_tokens": tokens})
	if err != nil {
		return nil, apierrors.Internal(apierrors.CodeInternal, "marshal count: %v", err)
	}
	return out, nil
}

func contentChars(v any) int64 {
	switch t := v.(type) {
	case string:
		return int64(len([]rune(t)))
	case []any:
		var n int64
		for _, item := range t {
			if obj, ok := item.(map[string]any); ok {
				if txt, ok := obj["text"].(string); ok {
					n += int64(len([]rune(txt)))
				}
			}
		}
		return n
	default:
		return 0
	}
}

func requestID(r *http.Request) string {
	if r == nil {
		return ""
	}
	if id := r.Header.Get("X-Request-Id"); id != "" {
		return id
	}
	return ids.NewRequestID()
}

// RelativePath strips the provider route prefix ("/openai", "/anthropic")
// so adapter handlers share one path convention with the recording proxy.
func RelativePath(prefix string, r *http.Request) string {
	return strings.TrimPrefix(r.URL.Path, prefix)
}
