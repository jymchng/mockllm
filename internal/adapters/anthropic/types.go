// Package anthropic implements the Anthropic-compatible adapter.
// Anthropic message shapes, stop reasons, usage blocks, and provider error
// structures are preserved verbatim (PRD section 9.2).
package anthropic

import (
	"net/http"

	"github.com/jymchng/mockllm/internal/replay"
)

// Handler serves Anthropic-compatible routes in replay mode.
type Handler struct {
	Replay *replay.Service
}

// NewHandler builds the Anthropic adapter.
func NewHandler(replaySvc *replay.Service) *Handler {
	return &Handler{Replay: replaySvc}
}

func relPath(r *http.Request) string {
	return replay.RelativePath("/anthropic", r)
}
