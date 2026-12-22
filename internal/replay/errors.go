// Package replay implements the deterministic replay engine: transcript
// resolution, replay sessions with independent cursors, request matching,
// exact response execution (including streaming), and mismatch handling.
// Replay never contacts an upstream provider unless hybrid fallback is
// explicitly enabled in configuration (PRD section 32, invariants 5 and 11).
package replay

import (
	"net/http"

	"github.com/jymchng/mockllm/internal/apierrors"
)

// MockLLM control headers.
const (
	HeaderTranscriptID    = "X-Mock-Transcript-ID"
	HeaderSessionID       = "X-Mock-Session-ID"
	HeaderMatchMode       = "X-Mock-Match-Mode"
	HeaderInteractionKey  = "X-Mock-Interaction-Key"
	HeaderSpeedMultiplier = "X-Mock-Speed-Multiplier"
	HeaderReplay          = "X-Mock-Replay"
	HeaderFallback        = "X-Mock-Fallback"
	HeaderSynthetic       = "X-Mock-Synthetic"
)

func mismatchError(details map[string]any) *apierrors.Error {
	e := apierrors.Unprocessable(apierrors.CodeReplayMismatch, "No matching interaction found")
	e.Details = details
	return e
}

func missingHeaderError() *apierrors.Error {
	e := apierrors.BadRequest(apierrors.CodeMissingTranscriptHeader,
		"replay requires the %s header; subscribe to a transcript first (POST /mock/v1/transcripts/{id}/subscribe) "+
			"and send %s and %s with every request", HeaderTranscriptID, HeaderTranscriptID, HeaderSessionID)
	return e
}

func writeProviderError(w http.ResponseWriter, r *http.Request, provider string, err error) {
	apierrors.WriteProvider(w, r, provider, err)
}
