package transcript

import (
	"context"

	"github.com/jymchng/mockllm/internal/apierrors"
	"github.com/jymchng/mockllm/internal/ids"
	"github.com/jymchng/mockllm/internal/storage"
)

func storageCanonicalKey(id string) string {
	return storage.TranscriptCanonicalKey(id)
}

// Subscribe binds a new independent replay session to a transcript
// (PRD section 13.1). Each subscription gets its own cursor; advancing one
// session never affects others (PRD section 13.2).
func (s *Service) Subscribe(ctx context.Context, transcriptID, sessionName string) (*storage.ReplaySession, *apierrors.Error) {
	meta, aerr := s.Get(ctx, transcriptID)
	if aerr != nil {
		return nil, aerr
	}
	if !meta.Replayable {
		return nil, apierrors.Unprocessable(apierrors.CodeTranscriptNotReplayable,
			"transcript %s is registered but not fully replayable (missing payloads or interactions)", transcriptID)
	}
	name := sessionName
	if name == "" {
		name = "subscription"
	}
	now := storage.NowUTC()
	sess := &storage.ReplaySession{
		ID:           ids.NewSession(),
		TenantID:     meta.TenantID,
		TranscriptID: transcriptID,
		Name:         name,
		Status:       SessionStatusActive,
		Cursor:       0,
		Auto:         false,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.store.CreateSession(ctx, sess); err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "create replay session: %v", err)
	}
	return sess, nil
}
