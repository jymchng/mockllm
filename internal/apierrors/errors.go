// Package apierrors defines the stable structured error format used by the
// MockLLM administrative API, plus provider-compatible renderings for the
// OpenAI and Anthropic compatible endpoints.
package apierrors

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/jymchng/mockllm/internal/ids"
)

// Stable error codes.
const (
	CodeBadRequest              = "BAD_REQUEST"
	CodeValidation              = "VALIDATION_ERROR"
	CodeNotFound                = "NOT_FOUND"
	CodeConflict                = "CONFLICT"
	CodeInvalidTransition       = "INVALID_TRANSITION"
	CodeRecordingNotActive      = "RECORDING_NOT_ACTIVE"
	CodeRecordingStopped        = "RECORDING_STOPPED"
	CodeRecordingIncomplete     = "RECORDING_INCOMPLETE"
	CodeTranscriptNotFound      = "TRANSCRIPT_NOT_FOUND"
	CodeTranscriptInvalid       = "TRANSCRIPT_INVALID"
	CodeTranscriptExists        = "TRANSCRIPT_EXISTS"
	CodeTranscriptNotReplayable = "TRANSCRIPT_NOT_REPLAYABLE"
	CodeSessionNotFound         = "SESSION_NOT_FOUND"
	CodeSessionClosed           = "SESSION_CLOSED"
	CodeSessionConflict         = "SESSION_CONFLICT"
	CodeReplayMismatch          = "REPLAY_MISMATCH"
	CodeMissingTranscriptHeader = "MISSING_TRANSCRIPT_HEADER"
	CodeBodyTooLarge            = "BODY_TOO_LARGE"
	CodeUpstreamError           = "UPSTREAM_ERROR"
	CodeStorageError            = "STORAGE_ERROR"
	CodeCaptureError            = "CAPTURE_ERROR"
	CodeInternal                = "INTERNAL"
)

// Error is the structured error type returned by MockLLM APIs.
type Error struct {
	Status    int            `json:"-"`
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Type      string         `json:"type,omitempty"`
	RequestID string         `json:"request_id,omitempty"`
	Details   map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// WithDetail attaches a detail field to the error.
func (e *Error) WithDetail(k string, v any) *Error {
	if e == nil {
		return nil
	}
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	e.Details[k] = v
	return e
}

// WithRequestID stamps the request identifier onto the error.
func (e *Error) WithRequestID(id string) *Error {
	if e == nil {
		return nil
	}
	e.RequestID = id
	return e
}

func New(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message, Type: code}
}

func BadRequest(code, format string, args ...any) *Error {
	return New(http.StatusBadRequest, code, fmt.Sprintf(format, args...))
}

func NotFound(code, format string, args ...any) *Error {
	return New(http.StatusNotFound, code, fmt.Sprintf(format, args...))
}

func Conflict(code, format string, args ...any) *Error {
	return New(http.StatusConflict, code, fmt.Sprintf(format, args...))
}

func Unprocessable(code, format string, args ...any) *Error {
	return New(http.StatusUnprocessableEntity, code, fmt.Sprintf(format, args...))
}

func Internal(code, format string, args ...any) *Error {
	return New(http.StatusInternalServerError, code, fmt.Sprintf(format, args...))
}

// From converts an arbitrary error into an *Error, wrapping unknown values as
// internal errors.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) && e != nil {
		return e
	}
	return Internal(CodeInternal, "%s", err.Error())
}

// requestID extracts the request id from the inbound request.
func requestID(r *http.Request) string {
	if r == nil {
		return ""
	}
	if id := r.Header.Get("X-Request-Id"); id != "" {
		return id
	}
	return ids.NewRequestID()
}

// payload renders the error into the generic MockLLM error envelope.
func payload(e *Error) map[string]any {
	if e == nil {
		e = Internal(CodeInternal, "unknown error")
	}
	inner := map[string]any{
		"code":    e.Code,
		"message": e.Message,
	}
	if e.Type != "" {
		inner["type"] = e.Type
	}
	if e.RequestID != "" {
		inner["request_id"] = e.RequestID
	}
	for k, v := range e.Details {
		inner[k] = v
	}
	return map[string]any{"error": inner}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	_ = enc.Encode(body)
}

// Write renders err as a structured JSON error on w using the generic
// MockLLM envelope (administrative API).
func Write(w http.ResponseWriter, r *http.Request, err error) {
	e := From(err)
	if r != nil && e.RequestID == "" {
		e.WithRequestID(requestID(r))
	}
	writeJSON(w, e.Status, payload(e))
}

// WriteProvider renders err using the error envelope expected by the given
// provider's SDKs ("openai" or "anthropic").
func WriteProvider(w http.ResponseWriter, r *http.Request, provider string, err error) {
	e := From(err)
	if r != nil && e.RequestID == "" {
		e.WithRequestID(requestID(r))
	}
	switch provider {
	case "anthropic":
		errType := "api_error"
		if e.Status >= 400 && e.Status < 500 {
			errType = "invalid_request_error"
		}
		inner := map[string]any{"type": errType, "message": e.Message}
		for k, v := range e.Details {
			inner[k] = v
		}
		writeJSON(w, e.Status, map[string]any{"type": "error", "error": inner})
	case "openai":
		inner := map[string]any{
			"message": e.Message,
			"type":    openaiType(e),
			"param":   nil,
			"code":    e.Code,
		}
		for k, v := range e.Details {
			inner[k] = v
		}
		writeJSON(w, e.Status, map[string]any{"error": inner})
	default:
		writeJSON(w, e.Status, payload(e))
	}
}

func openaiType(e *Error) string {
	switch {
	case e.Code == CodeReplayMismatch:
		return "replay_mismatch"
	case e.Status == http.StatusNotFound:
		return "not_found_error"
	case e.Status >= 400 && e.Status < 500:
		return "invalid_request_error"
	default:
		return "api_error"
	}
}
