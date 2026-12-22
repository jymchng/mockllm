package proxy

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/jymchng/mockllm/internal/apierrors"
	"github.com/jymchng/mockllm/internal/config"
	"github.com/jymchng/mockllm/internal/observability"
	"github.com/jymchng/mockllm/internal/recording"
)

// Handler serves the recording proxy: /record/{recID}/{provider}/...
type Handler struct {
	cfg     *config.Config
	log     *slog.Logger
	metrics *observability.Metrics
	tracer  *observability.Tracer
	rec     *recording.Service
	clients map[string]*http.Client
}

// NewHandler builds the recording proxy handler.
func NewHandler(cfg *config.Config, log *slog.Logger, metrics *observability.Metrics,
	tracer *observability.Tracer, rec *recording.Service, clients map[string]*http.Client) *Handler {
	return &Handler{cfg: cfg, log: log, metrics: metrics, tracer: tracer, rec: rec, clients: clients}
}

// Handle dispatches one proxied recording request.
func (h *Handler) Handle(w http.ResponseWriter, r *http.Request) {
	recID := chi.URLParam(r, "recID")
	provider := chi.URLParam(r, "provider")
	rest := chi.URLParam(r, "*")
	h.handle(recID, provider, rest, w, r)
}

func (h *Handler) handle(recID, provider, rest string, w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	start := time.Now()

	act, aerr := h.rec.ActiveRecording(ctx, recID)
	if aerr != nil {
		writeProviderError(w, r, provider, aerr)
		return
	}
	pc, ok := h.cfg.Providers[provider]
	if !ok {
		writeProviderError(w, r, provider, unknownProvider(provider, providerNames(h.cfg)))
		return
	}
	if !contains(act.Recording().Providers, provider) {
		writeProviderError(w, r, provider, notPermitted(recID, provider))
		return
	}
	settings := act.Settings()
	capture := h.cfg.Recording.Enabled && act.Recording().Status == recording.StatusActive
	seq := act.NextSequence()

	// Read the application request body (bounded).
	var reqBody []byte
	if r.Body != nil {
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, settings.MaxBodySize))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				if capture {
					cresp := &recording.CapturedResponse{CompletedAt: time.Now(), Error: "request body too large"}
					h.rec.RecordInteraction(recID, seq, h.capturedRequest(provider, rest, r, nil, start), cresp)
				}
				writeProviderError(w, r, provider, apierrors.BadRequest(apierrors.CodeBodyTooLarge,
					"request body exceeds max_body_size (%d)", settings.MaxBodySize))
				return
			}
			writeProviderError(w, r, provider, apierrors.BadRequest(apierrors.CodeBadRequest, "read request body: %v", err))
			return
		}
		reqBody = b
	}
	creq := h.capturedRequest(provider, rest, r, reqBody, start)

	// Build the upstream request.
	upstream := strings.TrimSuffix(pc.BaseURL, "/") + "/" + rest
	if r.URL.RawQuery != "" {
		upstream += "?" + r.URL.RawQuery
	}

	client := h.clients[provider]
	if client == nil {
		writeProviderError(w, r, provider, unknownProvider(provider, providerNames(h.cfg)))
		return
	}

	spanCtx, span := h.tracer.Start(ctx, "proxy.upstream")
	upReq, err := http.NewRequestWithContext(spanCtx, r.Method, upstream, bytes.NewReader(reqBody))
	if err != nil {
		span.End(err)
		writeProviderError(w, r, provider, apierrors.Internal(apierrors.CodeInternal, "build upstream request: %v", err))
		return
	}
	upReq.Header = FilterRequestHeaders(r.Header)

	cresp := &recording.CapturedResponse{CompletedAt: time.Now()}
	resp, err := client.Do(upReq)
	if err != nil {
		span.End(err)
		cresp.Error = err.Error()
		cresp.TransportErr = true
		if capture {
			h.rec.RecordInteraction(recID, seq, creq, cresp)
		}
		writeProviderError(w, r, provider, apierrors.New(http.StatusBadGateway, apierrors.CodeUpstreamError,
			"upstream provider request failed: "+err.Error()))
		return
	}
	defer resp.Body.Close()

	cresp.Status = resp.StatusCode
	cresp.Headers = resp.Header
	cresp.IsStreaming = isEventStream(resp.Header)

	// Forward response headers (hop-by-hop dropped; framing recalculated).
	for k, vals := range FilterResponseHeaders(resp.Header) {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}

	if cresp.IsStreaming {
		w.WriteHeader(resp.StatusCode)
		if capture && settings.Streaming {
			sc := recording.NewStreamCapture(w, func() {
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}, settings.MaxBodySize, settings.Timing, start)
			_, copyErr := io.Copy(sc, resp.Body)
			events, truncated := sc.Finish()
			cresp.Events = events
			cresp.Truncated = truncated
			h.classifyCopyError(cresp, copyErr, ctx)
		} else {
			_, copyErr := io.Copy(&flushWriter{w: w}, resp.Body)
			h.classifyCopyError(cresp, copyErr, ctx)
		}
	} else if capture && settings.Responses {
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, settings.MaxBodySize+1))
		oversize := int64(len(body)) > settings.MaxBodySize
		if rerr != nil && len(body) == 0 {
			span.End(rerr)
			cresp.Error = rerr.Error()
			cresp.TransportErr = true
			w.WriteHeader(http.StatusBadGateway)
			if capture {
				h.rec.RecordInteraction(recID, seq, creq, cresp)
			}
			return
		}
		if oversize {
			cresp.Body = body[:settings.MaxBodySize]
			cresp.Truncated = true
		} else {
			cresp.Body = body
		}
		w.WriteHeader(resp.StatusCode)
		_, werr := w.Write(body)
		if oversize && werr == nil {
			_, werr = io.Copy(&flushWriter{w: w}, resp.Body)
		}
		h.classifyCopyError(cresp, werr, ctx)
	} else {
		w.WriteHeader(resp.StatusCode)
		_, copyErr := io.Copy(&flushWriter{w: w}, resp.Body)
		h.classifyCopyError(cresp, copyErr, ctx)
	}

	span.End(nil)
	cresp.CompletedAt = time.Now()
	if capture {
		h.rec.RecordInteraction(recID, seq, creq, cresp)
	}
}

func (h *Handler) classifyCopyError(cresp *recording.CapturedResponse, copyErr error, ctx interface{ Err() error }) {
	if copyErr == nil {
		return
	}
	cresp.Error = copyErr.Error()
	if ctx.Err() != nil {
		cresp.ClientGone = true
		return
	}
	cresp.TransportErr = true
}

func (h *Handler) capturedRequest(provider, rest string, r *http.Request, body []byte, start time.Time) *recording.CapturedRequest {
	return &recording.CapturedRequest{
		Provider:  provider,
		Method:    r.Method,
		Path:      "/" + strings.Trim(rest, "/"),
		Query:     r.URL.RawQuery,
		Headers:   r.Header,
		Body:      body,
		StartedAt: start,
	}
}

func contains(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

func providerNames(cfg *config.Config) []string {
	names := make([]string, 0, len(cfg.Providers))
	for p := range cfg.Providers {
		names = append(names, p)
	}
	return names
}
