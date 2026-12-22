// Package openai implements the OpenAI-compatible adapter. Provider-specific
// request/response formats are preserved verbatim; OpenAI responses are
// never converted to or from other providers (PRD section 9.3).
package openai

import (
	"net/http"

	"github.com/mockllm/mockllm/internal/replay"
)

// Handler serves OpenAI-compatible routes in replay mode.
type Handler struct {
	Replay *replay.Service
}

// NewHandler builds the OpenAI adapter.
func NewHandler(replaySvc *replay.Service) *Handler {
	return &Handler{Replay: replaySvc}
}

func relPath(r *http.Request) string {
	return replay.RelativePath("/openai", r)
}
