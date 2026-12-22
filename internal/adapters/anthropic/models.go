package anthropic

import (
	"net/http"

	"github.com/jymchng/mockllm/internal/apierrors"
)

// Models serves GET /anthropic/v1/models with recorded replay first and a
// deterministic synthetic list derived from the transcript otherwise.
func (h *Handler) Models(w http.ResponseWriter, r *http.Request) {
	if h.Replay.TryServe("anthropic", relPath(r), w, r) {
		return
	}
	out, aerr := h.Replay.SyntheticModels("anthropic", r)
	if aerr != nil {
		apierrors.WriteProvider(w, r, "anthropic", aerr)
		return
	}
	w.Header().Set("X-Mock-Synthetic", "true")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// CountTokens serves POST /anthropic/v1/messages/count_tokens. Recorded
// interactions replay deterministically; when none is recorded, a
// deterministic character-based estimate is returned and marked with
// X-Mock-Synthetic.
func (h *Handler) CountTokens(w http.ResponseWriter, r *http.Request) {
	if h.Replay.TryServe("anthropic", relPath(r), w, r) {
		return
	}
	out, aerr := h.Replay.SyntheticCountTokens(r)
	if aerr != nil {
		apierrors.WriteProvider(w, r, "anthropic", aerr)
		return
	}
	w.Header().Set("X-Mock-Synthetic", "true")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}
