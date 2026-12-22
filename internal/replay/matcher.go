package replay

import (
	"strconv"

	"github.com/mockllm/mockllm/internal/apierrors"
	"github.com/mockllm/mockllm/internal/config"
	"github.com/mockllm/mockllm/internal/transcript"
)

// matchFromCursor finds the expected interaction for a request given the
// current session cursor. It returns nil plus mismatch details when nothing
// matches. Modes follow PRD section 14.3.
func (s *Service) matchFromCursor(loaded *transcript.Loaded, cursor int64, mode string,
	rc *reqContext, key string) (*transcript.CanonicalInteraction, map[string]any) {

	cands := make([]*transcript.CanonicalInteraction, 0, len(loaded.Interactions))
	for i := range loaded.Interactions {
		if loaded.Interactions[i].Sequence >= cursor {
			cands = append(cands, &loaded.Interactions[i])
		}
	}
	details := func(expected int64) map[string]any {
		return map[string]any{
			"expected_sequence": expected + 1,
			"provider":          rc.provider,
			"mode":              mode,
		}
	}

	switch mode {
	case config.MatchModeOrdered:
		if len(cands) == 0 {
			return nil, details(cursor)
		}
		c := cands[0]
		if !equalFold(c.Provider, rc.provider) || c.Method != rc.method || c.Path != rc.relPath {
			return nil, details(c.Sequence)
		}
		return c, nil

	case config.MatchModeKeyed:
		if key == "" {
			return nil, details(cursor)
		}
		for _, c := range cands {
			if c.Key == key {
				return c, nil
			}
		}
		return nil, details(cursor)

	case config.MatchModeNormalized:
		inHash, err := s.nNorm.Hash(rc.canonNormalized)
		if err != nil {
			return nil, details(cursor)
		}
		for _, c := range cands {
			if loaded.HashesNormalized[c.Sequence] == inHash {
				return c, nil
			}
		}
		return nil, details(cursor)

	default: // strict
		inHash, err := s.nStrict.Hash(rc.canonStrict)
		if err != nil {
			return nil, details(cursor)
		}
		for _, c := range cands {
			if loaded.HashesStrict[c.Sequence] == inHash {
				return c, nil
			}
		}
		return nil, details(cursor)
	}
}

func equalFold(a, b string) bool {
	return len(a) == len(b) && (a == b || lower(a) == lower(b))
}

func lower(s string) string {
	buf := []byte(s)
	for i := range buf {
		if buf[i] >= 'A' && buf[i] <= 'Z' {
			buf[i] += 'a' - 'A'
		}
	}
	return string(buf)
}

// modeFromRequest resolves the effective matching mode: per-request header
// override, otherwise the configured default.
func modeFromRequest(header, def string) (string, *apierrors.Error) {
	if header == "" {
		return def, nil
	}
	switch header {
	case config.MatchModeStrict, config.MatchModeNormalized, config.MatchModeOrdered, config.MatchModeKeyed:
		return header, nil
	default:
		return "", apierrors.BadRequest(apierrors.CodeBadRequest,
			"invalid %s value %q (expected strict, normalized, ordered, or keyed)", HeaderMatchMode, header)
	}
}

// parseSpeed reads the optional speed multiplier header, falling back to the
// configured default. Values are clamped to a sane range.
func parseSpeed(header string, def float64) float64 {
	speed := def
	if speed <= 0 {
		speed = 1.0
	}
	if header != "" {
		if v, err := strconv.ParseFloat(header, 64); err == nil && v > 0 {
			speed = v
		}
	}
	if speed < 0.001 {
		speed = 0.001
	}
	if speed > 1000 {
		speed = 1000
	}
	return speed
}
