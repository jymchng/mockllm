package anthropic

import "net/http"

// Messages serves POST /anthropic/v1/messages.
func (h *Handler) Messages(w http.ResponseWriter, r *http.Request) {
	h.Replay.Serve("anthropic", relPath(r), w, r)
}
