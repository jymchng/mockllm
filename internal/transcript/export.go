package transcript

import (
	"context"
	"encoding/json"

	"github.com/jymchng/mockllm/internal/apierrors"
	"github.com/jymchng/mockllm/internal/storage"
)

// Export renders a transcript (canonical document plus metadata) as
// portable JSON (PRD section 26.1). Exported transcripts are usable on
// another MockLLM installation without the original recording database
// (PRD section 26.3).
func (s *Service) Export(ctx context.Context, id string) ([]byte, *apierrors.Error) {
	meta, aerr := s.Get(ctx, id)
	if aerr != nil {
		return nil, aerr
	}
	raw, err := s.blobs.Get(ctx, storageCanonicalKey(id))
	if err != nil {
		return nil, apierrors.Unprocessable(apierrors.CodeTranscriptInvalid,
			"transcript %s canonical document is missing", id)
	}
	var canon Canonical
	if err := json.Unmarshal(raw, &canon); err != nil {
		return nil, apierrors.Unprocessable(apierrors.CodeTranscriptInvalid,
			"transcript %s is corrupt: %v", id, err)
	}
	out, merr := json.Marshal(Export{Transcript: &canon, Meta: MetaOf(meta)})
	if merr != nil {
		return nil, apierrors.Internal(apierrors.CodeInternal, "marshal export: %v", merr)
	}
	return out, nil
}

// Import validates an exported transcript and registers it (PRD 26.2).
// When preserveIDs is true the original transcript ID is kept (idempotent
// when content is identical); otherwise a new transcript is created.
func (s *Service) Import(ctx context.Context, data []byte, preserveIDs bool) (*storage.Transcript, *apierrors.Error) {
	var wrapped Export
	if err := json.Unmarshal(data, &wrapped); err == nil && wrapped.Transcript != nil {
		c := wrapped.Transcript
		if preserveIDs && wrapped.Meta != nil && wrapped.Meta.ContentHash != "" && c.ID != "" {
			hash, herr := s.hash(c)
			if herr != nil {
				return nil, apierrors.Unprocessable(apierrors.CodeTranscriptInvalid, "cannot hash transcript: %v", herr)
			}
			if hash != wrapped.Meta.ContentHash {
				return nil, apierrors.Unprocessable(apierrors.CodeTranscriptInvalid,
					"content hash mismatch: declared %s, computed %s", wrapped.Meta.ContentHash, hash)
			}
		}
		if !preserveIDs {
			c.ID = ""
		}
		return s.Register(ctx, c)
	}

	var c Canonical
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, apierrors.BadRequest(apierrors.CodeTranscriptInvalid,
			"body is not a transcript (canonical or export envelope): %v", err)
	}
	if !preserveIDs {
		c.ID = ""
	}
	return s.Register(ctx, &c)
}
