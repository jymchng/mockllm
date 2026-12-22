// Package ids generates MockLLM prefixed identifiers.
package ids

import (
	"crypto/rand"
	"encoding/hex"
)

// New returns a new prefixed identifier such as "rec_1a2b3c4d5e6f7a8b".
func New(prefix string) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		// Cryptographic randomness should never fail here; fall back to a
		// constant token rather than panicking in a request path.
		return prefix + "_0000000000000000"
	}
	return prefix + "_" + hex.EncodeToString(b)
}

func NewRecording() string   { return New("rec") }
func NewInteraction() string { return New("int") }
func NewStreamEvent() string { return New("sev") }
func NewTranscript() string  { return New("tr") }
func NewSession() string     { return New("sess") }
func NewExecution() string   { return New("rex") }
func NewRequestID() string   { return New("req") }
