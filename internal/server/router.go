package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/mockllm/mockllm/internal/adapters/anthropic"
	"github.com/mockllm/mockllm/internal/adapters/openai"
	"github.com/mockllm/mockllm/internal/apierrors"
	"github.com/mockllm/mockllm/internal/config"
	"github.com/mockllm/mockllm/internal/observability"
	"github.com/mockllm/mockllm/internal/proxy"
	"github.com/mockllm/mockllm/internal/recording"
	"github.com/mockllm/mockllm/internal/replay"
	"github.com/mockllm/mockllm/internal/storage"
	"github.com/mockllm/mockllm/internal/transcript"
)

// Deps carries the services the router needs.
type Deps struct {
	Cfg        *config.Config
	Log        *slog.Logger
	Metrics    *observability.Metrics
	Store      storage.Store
	Recording  *recording.Service
	Transcript *transcript.Service
	Replay     *replay.Service
	Proxy      *proxy.Handler
	Ready      func() error
}

// BuildRouter assembles all MockLLM routes.
func BuildRouter(d *Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(RequestID)
	r.Use(Recover(d.Log))
	r.Use(AccessLog(d.Log, d.Metrics))

	r.Get("/health", healthHandler())
	r.Get("/health/live", healthHandler())
	r.Get("/health/ready", readyHandler(d))
	r.Get("/metrics", d.Metrics.Handler())

	r.Route("/mock/v1", func(admin chi.Router) {
		admin.Post("/recordings", d.createRecording)
		admin.Get("/recordings", d.listRecordings)
		admin.Get("/recordings/{id}", d.getRecording)
		admin.Post("/recordings/{id}/stop", d.stopRecording)
		admin.Post("/recordings/{id}/pause", d.pauseRecording)
		admin.Post("/recordings/{id}/resume", d.resumeRecording)
		admin.Get("/recordings/{id}/interactions", d.listInteractions)
		admin.Get("/recordings/{id}/interactions/{iid}", d.getInteraction)
		admin.Post("/recordings/{id}/compile", d.compileRecording)
		admin.Get("/recordings/{id}/export", d.exportRecording)
		admin.Delete("/recordings/{id}", d.deleteRecording)

		admin.Post("/transcripts", d.registerTranscript)
		admin.Get("/transcripts", d.listTranscripts)
		admin.Post("/transcripts/import", d.importTranscript)
		admin.Get("/transcripts/{id}", d.getTranscript)
		admin.Delete("/transcripts/{id}", d.deleteTranscript)
		admin.Post("/transcripts/{id}/subscribe", d.subscribeTranscript)
		admin.Get("/transcripts/{id}/export", d.exportTranscript)

		admin.Get("/sessions", d.listSessions)
		admin.Get("/sessions/{id}", d.getSession)
		admin.Post("/sessions/{id}/reset", d.resetSession)
		admin.Post("/sessions/{id}/close", d.closeSession)
		admin.Get("/sessions/{id}/history", d.sessionHistory)
	})

	openaiH := openai.NewHandler(d.Replay)
	r.Route("/openai", func(pr chi.Router) {
		pr.Post("/v1/chat/completions", openaiH.ChatCompletions)
		pr.Post("/v1/responses", openaiH.Responses)
		pr.Post("/v1/embeddings", openaiH.Embeddings)
		pr.Get("/v1/models", openaiH.Models)
	})

	anthropicH := anthropic.NewHandler(d.Replay)
	r.Route("/anthropic", func(pr chi.Router) {
		pr.Post("/v1/messages", anthropicH.Messages)
		pr.Post("/v1/messages/count_tokens", anthropicH.CountTokens)
		pr.Get("/v1/models", anthropicH.Models)
	})

	// Recording proxy catch-all (PRD section 10.3).
	r.HandleFunc("/record/{recID}/{provider}/*", d.Proxy.Handle)
	r.HandleFunc("/record/{recID}/{provider}", d.Proxy.Handle)

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		apierrors.Write(w, r, apierrors.NotFound(apierrors.CodeNotFound, "route %s not found", r.URL.Path))
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		apierrors.Write(w, r, apierrors.New(http.StatusMethodNotAllowed, apierrors.CodeBadRequest,
			"method "+r.Method+" not allowed on "+r.URL.Path))
	})
	return r
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) *apierrors.Error {
	maxBody := int64(256 << 20)
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	if err := dec.Decode(dst); err != nil {
		if allowEmpty && err == io.EOF {
			return nil
		}
		return apierrors.BadRequest(apierrors.CodeValidation, "invalid JSON body: %v", err)
	}
	return nil
}

func (d *Deps) createRecording(w http.ResponseWriter, r *http.Request) {
	var req recording.CreateRequest
	if aerr := readJSON(w, r, &req, false); aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	dto, aerr := d.Recording.Create(r.Context(), &req)
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusCreated, dto)
}

func (d *Deps) listRecordings(w http.ResponseWriter, r *http.Request) {
	dtos, aerr := d.Recording.List(r.Context())
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": dtos, "total": len(dtos)})
}

func (d *Deps) getRecording(w http.ResponseWriter, r *http.Request) {
	dto, aerr := d.Recording.Get(r.Context(), chi.URLParam(r, "id"))
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (d *Deps) stopRecording(w http.ResponseWriter, r *http.Request) {
	dto, aerr := d.Recording.Stop(r.Context(), chi.URLParam(r, "id"))
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (d *Deps) pauseRecording(w http.ResponseWriter, r *http.Request) {
	dto, aerr := d.Recording.Pause(r.Context(), chi.URLParam(r, "id"))
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (d *Deps) resumeRecording(w http.ResponseWriter, r *http.Request) {
	dto, aerr := d.Recording.Resume(r.Context(), chi.URLParam(r, "id"))
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (d *Deps) listInteractions(w http.ResponseWriter, r *http.Request) {
	dtos, aerr := d.Recording.ListInteractionDTOs(r.Context(), chi.URLParam(r, "id"))
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": dtos, "total": len(dtos)})
}

func (d *Deps) getInteraction(w http.ResponseWriter, r *http.Request) {
	dto, aerr := d.Recording.GetInteractionDTO(r.Context(), chi.URLParam(r, "id"), chi.URLParam(r, "iid"))
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (d *Deps) compileRecording(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	var req recording.CompileRequest
	if aerr := readJSON(w, r, &req, false); aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	rec, ints, aerr := d.Recording.LoadWithInteractions(ctx, id)
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	if !recording.CanTransition(rec.Status, recording.StatusCompiling) {
		apierrors.Write(w, r, apierrors.Conflict(apierrors.CodeInvalidTransition,
			"recording %s in status %q cannot be compiled (must be stopped or incomplete)", id, rec.Status))
		return
	}
	opts := transcript.CompileOptions{
		Name:                  req.Name,
		IncludeStreaming:      req.IncludeStreaming == nil || *req.IncludeStreaming,
		IncludeErrors:         req.IncludeErrors != nil && *req.IncludeErrors,
		ValidateReplayability: req.ValidateReplayability == nil || *req.ValidateReplayability,
	}
	t, aerr := d.Transcript.CompileFromRecording(ctx, rec, ints, opts)
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	if aerr := d.Recording.MarkCompiled(ctx, id); aerr != nil {
		d.Log.Warn("compile succeeded but marking recording compiled failed", "recording_id", id, "error", aerr)
	}
	writeJSON(w, http.StatusOK, recording.CompileResponse{
		TranscriptID:     t.ID,
		RecordingID:      rec.ID,
		Name:             t.Name,
		Status:           t.Status,
		InteractionCount: t.InteractionCount,
		Replayable:       t.Replayable,
		ContentHash:      t.ContentHash,
		CreatedAt:        t.CreatedAt,
	})
}

func (d *Deps) exportRecording(w http.ResponseWriter, r *http.Request) {
	out, aerr := d.Recording.ExportRecording(r.Context(), chi.URLParam(r, "id"))
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", "attachment; filename=\"recording.json\"")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func (d *Deps) deleteRecording(w http.ResponseWriter, r *http.Request) {
	if aerr := d.Recording.Delete(r.Context(), chi.URLParam(r, "id")); aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (d *Deps) registerTranscript(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 256<<20))
	if err != nil {
		apierrors.Write(w, r, apierrors.BadRequest(apierrors.CodeBadRequest, "read body: %v", err))
		return
	}
	t, aerr := d.Transcript.Import(r.Context(), body, true)
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusCreated, transcript.MetaOf(t))
}

func (d *Deps) importTranscript(w http.ResponseWriter, r *http.Request) {
	preserveIDs := r.URL.Query().Get("preserve_ids") != "false"
	body, err := io.ReadAll(io.LimitReader(r.Body, 256<<20))
	if err != nil {
		apierrors.Write(w, r, apierrors.BadRequest(apierrors.CodeBadRequest, "read body: %v", err))
		return
	}
	t, aerr := d.Transcript.Import(r.Context(), body, preserveIDs)
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusCreated, transcript.MetaOf(t))
}

func (d *Deps) listTranscripts(w http.ResponseWriter, r *http.Request) {
	ts, aerr := d.Transcript.List(r.Context())
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	metas := make([]*transcript.Meta, 0, len(ts))
	for _, t := range ts {
		metas = append(metas, transcript.MetaOf(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": metas, "total": len(metas)})
}

func (d *Deps) getTranscript(w http.ResponseWriter, r *http.Request) {
	t, aerr := d.Transcript.Get(r.Context(), chi.URLParam(r, "id"))
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusOK, transcript.MetaOf(t))
}

func (d *Deps) deleteTranscript(w http.ResponseWriter, r *http.Request) {
	if aerr := d.Transcript.Delete(r.Context(), chi.URLParam(r, "id")); aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (d *Deps) subscribeTranscript(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionName string `json:"session_name"`
	}
	if aerr := readJSON(w, r, &req, true); aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	sess, aerr := d.Transcript.Subscribe(r.Context(), chi.URLParam(r, "id"), req.SessionName)
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"transcript_id": sess.TranscriptID,
		"session_id":    sess.ID,
		"status":        "subscribed",
		"cursor":        sess.Cursor,
		"created_at":    sess.CreatedAt,
	})
}

func (d *Deps) exportTranscript(w http.ResponseWriter, r *http.Request) {
	out, aerr := d.Transcript.Export(r.Context(), chi.URLParam(r, "id"))
	if aerr != nil {
		apierrors.Write(w, r, aerr)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", "attachment; filename=\"transcript.json\"")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func sessionDTO(s *storage.ReplaySession) map[string]any {
	return map[string]any{
		"session_id":    s.ID,
		"transcript_id": s.TranscriptID,
		"name":          s.Name,
		"status":        s.Status,
		"cursor":        s.Cursor,
		"auto":          s.Auto,
		"created_at":    s.CreatedAt,
		"updated_at":    s.UpdatedAt,
		"closed_at":     s.ClosedAt,
	}
}

func (d *Deps) listSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := d.Store.ListSessions(r.Context(), r.URL.Query().Get("transcript_id"))
	if err != nil {
		apierrors.Write(w, r, apierrors.Internal(apierrors.CodeStorageError, "list sessions: %v", err))
		return
	}
	items := make([]map[string]any, 0, len(sessions))
	for _, s := range sessions {
		items = append(items, sessionDTO(s))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

func (d *Deps) getSession(w http.ResponseWriter, r *http.Request) {
	sess, err := d.Store.GetSession(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		apierrors.Write(w, r, mapErr(err, "session", chi.URLParam(r, "id")))
		return
	}
	writeJSON(w, http.StatusOK, sessionDTO(sess))
}

func (d *Deps) resetSession(w http.ResponseWriter, r *http.Request) {
	sess, err := d.Store.GetSession(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		apierrors.Write(w, r, mapErr(err, "session", chi.URLParam(r, "id")))
		return
	}
	sess.Cursor = 0
	sess.Status = transcript.SessionStatusActive
	sess.ClosedAt = ""
	sess.UpdatedAt = storage.NowUTC()
	if err := d.Store.UpdateSession(r.Context(), sess); err != nil {
		apierrors.Write(w, r, apierrors.Internal(apierrors.CodeStorageError, "reset session: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, sessionDTO(sess))
}

func (d *Deps) closeSession(w http.ResponseWriter, r *http.Request) {
	sess, err := d.Store.GetSession(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		apierrors.Write(w, r, mapErr(err, "session", chi.URLParam(r, "id")))
		return
	}
	sess.Status = transcript.SessionStatusClosed
	sess.ClosedAt = storage.NowUTC()
	sess.UpdatedAt = sess.ClosedAt
	if err := d.Store.UpdateSession(r.Context(), sess); err != nil {
		apierrors.Write(w, r, apierrors.Internal(apierrors.CodeStorageError, "close session: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, sessionDTO(sess))
}

func (d *Deps) sessionHistory(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := d.Store.GetSession(r.Context(), id); err != nil {
		apierrors.Write(w, r, mapErr(err, "session", chi.URLParam(r, "id")))
		return
	}
	execs, err := d.Store.ListExecutions(r.Context(), id)
	if err != nil {
		apierrors.Write(w, r, apierrors.Internal(apierrors.CodeStorageError, "list executions: %v", err))
		return
	}
	items := make([]map[string]any, 0, len(execs))
	for _, e := range execs {
		items = append(items, map[string]any{
			"execution_id":    e.ID,
			"session_id":      e.SessionID,
			"interaction_id":  e.InteractionID,
			"request_hash":    e.RequestHash,
			"status":          e.Status,
			"started_at":      e.StartedAt,
			"completed_at":    e.CompletedAt,
			"mismatch_reason": e.MismatchReason,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

func mapErr(err error, entity, id string) error {
	if err == storage.ErrNotFound {
		return apierrors.NotFound(apierrors.CodeNotFound, "%s %s not found", entity, id)
	}
	return apierrors.Internal(apierrors.CodeStorageError, "load %s: %v", entity, err)
}
