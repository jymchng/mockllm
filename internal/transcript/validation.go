package transcript

import (
	"sort"

	"github.com/jymchng/mockllm/internal/apierrors"
)

// Validate checks canonical transcript structure (PRD section 26.2).
func Validate(c *Canonical) *apierrors.Error {
	if c == nil {
		return apierrors.BadRequest(apierrors.CodeTranscriptInvalid, "transcript is nil")
	}
	if c.Version != CanonicalVersion {
		return apierrors.BadRequest(apierrors.CodeTranscriptInvalid,
			"unsupported transcript version %q (expected %q)", c.Version, CanonicalVersion)
	}
	if c.Name == "" {
		return apierrors.BadRequest(apierrors.CodeTranscriptInvalid, "transcript name is required")
	}
	for i := range c.Interactions {
		in := &c.Interactions[i]
		if in.Provider == "" {
			return apierrors.BadRequest(apierrors.CodeTranscriptInvalid,
				"interaction %d: provider is required", in.Sequence)
		}
		if in.Method == "" || in.Path == "" {
			return apierrors.BadRequest(apierrors.CodeTranscriptInvalid,
				"interaction %d: method and path are required", in.Sequence)
		}
		if in.Response.Status == 0 {
			return apierrors.BadRequest(apierrors.CodeTranscriptInvalid,
				"interaction %d: response status is required", in.Sequence)
		}
	}
	for i := 1; i < len(c.Interactions); i++ {
		if c.Interactions[i].Sequence <= c.Interactions[i-1].Sequence {
			return apierrors.BadRequest(apierrors.CodeTranscriptInvalid,
				"interaction sequences must be strictly increasing (position %d)", i)
		}
	}
	return nil
}

// SortInteractions orders interactions by sequence in place.
func SortInteractions(in []CanonicalInteraction) {
	sort.SliceStable(in, func(i, j int) bool { return in[i].Sequence < in[j].Sequence })
}

// Replayability reports whether every interaction carries enough data to be
// replayed (PRD invariant 15: no transcript may be represented as fully
// replayable if required interactions or payloads are missing).
func Replayability(c *Canonical) (bool, []string) {
	if c == nil || len(c.Interactions) == 0 {
		return false, []string{"transcript has no interactions"}
	}
	var reasons []string
	for i := range c.Interactions {
		in := &c.Interactions[i]
		label := "interaction " + itoa(in.Sequence)
		if in.Response.Status == 0 {
			reasons = append(reasons, label+": missing response status")
			continue
		}
		if in.Streaming && len(in.Events) == 0 {
			reasons = append(reasons, label+": streaming interaction has no events")
			continue
		}
		if !in.Streaming && in.Response.Body == nil && len(in.Response.BodyRaw) == 0 && in.Response.Status != 204 {
			reasons = append(reasons, label+": missing response payload")
		}
	}
	return len(reasons) == 0, reasons
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
