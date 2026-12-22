package openai

import "net/http"

// ChatCompletions serves POST /openai/v1/chat/completions.
func (h *Handler) ChatCompletions(w http.ResponseWriter, r *http.Request) {
	h.Replay.Serve("openai", relPath(r), w, r)
}

// Responses serves POST /openai/v1/responses (Responses API, P1).
func (h *Handler) Responses(w http.ResponseWriter, r *http.Request) {
	h.Replay.Serve("openai", relPath(r), w, r)
}

// Embeddings serves POST /openai/v1/embeddings (P1).
func (h *Handler) Embeddings(w http.ResponseWriter, r *http.Request) {
	h.Replay.Serve("openai", relPath(r), w, r)
}
