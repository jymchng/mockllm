package recording

import (
	"context"
	"encoding/json"

	"github.com/mockllm/mockllm/internal/apierrors"
	"github.com/mockllm/mockllm/internal/matchutil"
	"github.com/mockllm/mockllm/internal/storage"
)

// Interaction metadata-only DTO for list endpoints.
func (s *Service) ListInteractionDTOs(ctx context.Context, recID string) ([]*InteractionDTO, *apierrors.Error) {
	if _, aerr := s.getRecording(ctx, recID); aerr != nil {
		return nil, aerr
	}
	ints, err := s.store.ListInteractions(ctx, recID)
	if err != nil {
		return nil, apierrors.Internal(apierrors.CodeStorageError, "list interactions: %v", err)
	}
	out := make([]*InteractionDTO, 0, len(ints))
	for _, in := range ints {
		out = append(out, interactionDTO(in, false, nil))
	}
	return out, nil
}

// GetInteractionDTO returns one interaction with bodies and stream events.
func (s *Service) GetInteractionDTO(ctx context.Context, recID, interactionID string) (*InteractionDTO, *apierrors.Error) {
	if _, aerr := s.getRecording(ctx, recID); aerr != nil {
		return nil, aerr
	}
	in, err := s.store.GetInteraction(ctx, recID, interactionID)
	if err != nil {
		return nil, apierrors.NotFound(apierrors.CodeNotFound, "interaction %s not found", interactionID)
	}
	if in.RequestBodyRef != "" {
		if body, gerr := s.blobs.Get(ctx, in.RequestBodyRef); gerr == nil {
			in.RequestBody = body
		}
	}
	if in.ResponseBodyRef != "" {
		if body, gerr := s.blobs.Get(ctx, in.ResponseBodyRef); gerr == nil {
			in.ResponseBody = body
		}
	}
	events, serr := s.store.ListStreamEvents(ctx, in.ID)
	if serr == nil {
		for _, ev := range events {
			if ev.RawDataRef != "" {
				if raw, gerr := s.blobs.Get(ctx, ev.RawDataRef); gerr == nil {
					ev.RawData = raw
				}
			}
		}
		in.Events = events
	}
	return interactionDTO(in, true, in.Events), nil
}

func decodeHeaders(b []byte) map[string][]string {
	out := map[string][]string{}
	if len(b) == 0 {
		return out
	}
	_ = json.Unmarshal(b, &out)
	return out
}

func interactionDTO(in *storage.RecordedInteraction, withBodies bool, events []*storage.StreamEvent) *InteractionDTO {
	dto := &InteractionDTO{
		InteractionID:   in.ID,
		RecordingID:     in.RecordingID,
		Sequence:        in.Sequence,
		Provider:        in.Provider,
		Method:          in.Method,
		Path:            in.Path,
		Query:           in.Query,
		RequestHeaders:  decodeHeaders(in.RequestHeaders),
		RequestHash:     in.RequestHash,
		ResponseStatus:  in.ResponseStatus,
		ResponseHeaders: decodeHeaders(in.ResponseHeaders),
		ResponseHash:    in.ResponseHash,
		IsStreaming:     in.IsStreaming,
		StartedAt:       in.StartedAt,
		CompletedAt:     in.CompletedAt,
		DurationMs:      in.DurationMs,
		Error:           in.Error,
		CaptureStatus:   in.CaptureStatus,
	}
	if withBodies {
		dto.RequestBody = matchutil.CanonicalBody(in.RequestBody)
		dto.ResponseBody = matchutil.CanonicalBody(in.ResponseBody)
	}
	if len(events) > 0 {
		dto.Events = make([]EventDTO, 0, len(events))
		for _, ev := range events {
			ed := EventDTO{
				Sequence:          ev.Sequence,
				EventType:         ev.EventType,
				RawData:           string(ev.RawData),
				TimestampOffsetMs: ev.TimestampOffsetMs,
			}
			if ev.ParsedData != "" {
				var parsed any
				if json.Unmarshal([]byte(ev.ParsedData), &parsed) == nil {
					ed.ParsedData = parsed
				} else {
					ed.ParsedData = ev.ParsedData
				}
			}
			dto.Events = append(dto.Events, ed)
		}
	}
	return dto
}

// recordingExportShape is the GET /mock/v1/recordings/{id}/export payload.
type recordingExportShape struct {
	Recording    *storage.Recording `json:"recording"`
	Interactions []*InteractionDTO  `json:"interactions"`
}

// ExportRecording renders a full recording (with bodies and events) as JSON.
func (s *Service) ExportRecording(ctx context.Context, id string) ([]byte, *apierrors.Error) {
	rec, ints, aerr := s.LoadWithInteractions(ctx, id)
	if aerr != nil {
		return nil, aerr
	}
	dtos := make([]*InteractionDTO, 0, len(ints))
	for _, in := range ints {
		dtos = append(dtos, interactionDTO(in, true, in.Events))
	}
	out, err := json.Marshal(recordingExportShape{Recording: rec, Interactions: dtos})
	if err != nil {
		return nil, apierrors.Internal(apierrors.CodeInternal, "marshal export: %v", err)
	}
	return out, nil
}
