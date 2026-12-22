package replay

import (
	"context"
	"errors"

	"github.com/mockllm/mockllm/internal/apierrors"
	"github.com/mockllm/mockllm/internal/ids"
	"github.com/mockllm/mockllm/internal/storage"
	"github.com/mockllm/mockllm/internal/transcript"
)

// resolveSession returns the replay session for a request. With no session
// header, an automatic per-transcript default session is resolved or created
// (PRD section 13.3). Sessions bound to another transcript are rejected.
func (s *Service) resolveSession(ctx context.Context, transcriptID, sessionID string) (*storage.ReplaySession, *apierrors.Error) {
	if sessionID == "" {
		return s.resolveAutoSession(ctx, transcriptID)
	}
	sess, err := s.store.GetSession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, apierrors.NotFound(apierrors.CodeSessionNotFound, "replay session %s not found", sessionID)
		}
		return nil, apierrors.Internal(apierrors.CodeStorageError, "load session: %v", err)
	}
	if sess.TranscriptID != transcriptID {
		return nil, apierrors.Conflict(apierrors.CodeSessionConflict,
			"session %s is bound to transcript %s, not %s", sessionID, sess.TranscriptID, transcriptID)
	}
	if sess.Status != transcript.SessionStatusActive {
		return nil, apierrors.Conflict(apierrors.CodeSessionClosed,
			"replay session %s is %s", sessionID, sess.Status)
	}
	return sess, nil
}

func (s *Service) resolveAutoSession(ctx context.Context, transcriptID string) (*storage.ReplaySession, *apierrors.Error) {
	name := s.cfg.Replay.Matching.DefaultSessionName
	if name == "" {
		name = "default"
	}
	sessions, err := s.store.ListSessions(ctx, transcriptID)
	if err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "list sessions: %v", err)
	}
	for _, sess := range sessions {
		if sess.Auto && sess.Name == name && sess.Status == transcript.SessionStatusActive {
			return sess, nil
		}
	}
	now := storage.NowUTC()
	sess := &storage.ReplaySession{
		ID:           ids.NewSession(),
		TenantID:     s.cfg.Tenant,
		TranscriptID: transcriptID,
		Name:         name,
		Status:       transcript.SessionStatusActive,
		Cursor:       0,
		Auto:         true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.store.CreateSession(ctx, sess); err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "create default session: %v", err)
	}
	return sess, nil
}

// getSession loads a session by ID with error mapping.
func (s *Service) getSession(ctx context.Context, id string) (*storage.ReplaySession, *apierrors.Error) {
	sess, err := s.store.GetSession(ctx, id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, apierrors.NotFound(apierrors.CodeSessionNotFound, "replay session %s not found", id)
		}
		return nil, apierrors.Internal(apierrors.CodeStorageError, "load session: %v", err)
	}
	return sess, nil
}
