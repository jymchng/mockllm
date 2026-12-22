package openai

import (
	"net/http"

	"github.com/mockllm/mockllm/internal/apierrors"
)

// Models serves GET /openai/v1/models. A recorded models interaction is
// replayed deterministically; when the transcript does not include one, a
// deterministic synthetic model list derived from the transcript's recorded
// requests is returned and marked with X-Mock-Synthetic.
func (h *Handler) Models(w http.ResponseWriter, r *http.Request) {
	if h.Replay.TryServe("openai", relPath(r), w, r) {
		return
	}
	out, aerr := h.Replay.SyntheticModels("openai", r)
	if aerr != nil {
		apierrors.WriteProvider(w, r, "openai", aerr)
		return
	}
	w.Header().Set("X-Mock-Synthetic", "true")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}
