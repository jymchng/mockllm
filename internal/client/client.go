// Package client is the small HTTP client the MockLLM CLI uses to talk to a
// running server's administrative API.
package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client talks to the MockLLM admin API.
type Client struct {
	Base string
	HTTP *http.Client
}

// New builds a client for the given server base URL.
func New(base string) *Client {
	return &Client{
		Base: strings.TrimSuffix(strings.TrimSpace(base), "/"),
		HTTP: &http.Client{Timeout: 60 * time.Second},
	}
}

func (c *Client) do(method, path string, body []byte, out any) error {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, c.Base+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("server unreachable at %s: %w", c.Base, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var e struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error.Code != "" {
			return fmt.Errorf("server error (%d): %s: %s", resp.StatusCode, e.Error.Code, e.Error.Message)
		}
		return fmt.Errorf("server error (%d): %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

func (c *Client) get(path string, out any) error { return c.do(http.MethodGet, path, nil, out) }
func (c *Client) post(path string, body []byte, out any) error {
	return c.do(http.MethodPost, path, body, out)
}
func (c *Client) del(path string, out any) error { return c.do(http.MethodDelete, path, nil, out) }

func (c *Client) postJSON(path string, v any, out any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.post(path, body, out)
}

// Health fetches /health.
func (c *Client) Health() (map[string]any, error) {
	var out map[string]any
	err := c.get("/health", &out)
	return out, err
}

// CreateRecording starts a recording session.
func (c *Client) CreateRecording(req map[string]any) (map[string]any, error) {
	var out map[string]any
	err := c.postJSON("/mock/v1/recordings", req, &out)
	return out, err
}

// ListRecordings lists recordings.
func (c *Client) ListRecordings() (map[string]any, error) {
	var out map[string]any
	err := c.get("/mock/v1/recordings", &out)
	return out, err
}

// GetRecording fetches one recording.
func (c *Client) GetRecording(id string) (map[string]any, error) {
	var out map[string]any
	err := c.get("/mock/v1/recordings/"+id, &out)
	return out, err
}

// StopRecording stops a recording.
func (c *Client) StopRecording(id string) (map[string]any, error) {
	var out map[string]any
	err := c.post("/mock/v1/recordings/"+id+"/stop", nil, &out)
	return out, err
}

// CompileRecording compiles a recording into a transcript.
func (c *Client) CompileRecording(id string, req map[string]any) (map[string]any, error) {
	var out map[string]any
	err := c.postJSON("/mock/v1/recordings/"+id+"/compile", req, &out)
	return out, err
}

// ListInteractions lists a recording's interaction metadata.
func (c *Client) ListInteractions(id string) (map[string]any, error) {
	var out map[string]any
	err := c.get("/mock/v1/recordings/"+id+"/interactions", &out)
	return out, err
}

// ExportRecording exports a full recording as JSON bytes.
func (c *Client) ExportRecording(id string) ([]byte, error) {
	var raw json.RawMessage
	if err := c.get("/mock/v1/recordings/"+id+"/export", &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// ListTranscripts lists transcripts.
func (c *Client) ListTranscripts() (map[string]any, error) {
	var out map[string]any
	err := c.get("/mock/v1/transcripts", &out)
	return out, err
}

// GetTranscript fetches transcript metadata.
func (c *Client) GetTranscript(id string) (map[string]any, error) {
	var out map[string]any
	err := c.get("/mock/v1/transcripts/"+id, &out)
	return out, err
}

// DeleteTranscript deletes a transcript.
func (c *Client) DeleteTranscript(id string) (map[string]any, error) {
	var out map[string]any
	err := c.del("/mock/v1/transcripts/"+id, &out)
	return out, err
}

// Subscribe binds a new replay session to a transcript.
func (c *Client) Subscribe(id, sessionName string) (map[string]any, error) {
	req := map[string]any{}
	if sessionName != "" {
		req["session_name"] = sessionName
	}
	var out map[string]any
	err := c.postJSON("/mock/v1/transcripts/"+id+"/subscribe", req, &out)
	return out, err
}

// ExportTranscript exports a portable transcript.
func (c *Client) ExportTranscript(id string) ([]byte, error) {
	var raw json.RawMessage
	if err := c.get("/mock/v1/transcripts/"+id+"/export", &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// ImportTranscript imports a transcript document.
func (c *Client) ImportTranscript(data []byte, preserveIDs bool) (map[string]any, error) {
	path := "/mock/v1/transcripts/import"
	if !preserveIDs {
		path += "?preserve_ids=false"
	}
	var out map[string]any
	err := c.post(path, data, &out)
	return out, err
}

// ListSessions lists replay sessions, optionally per transcript.
func (c *Client) ListSessions(transcriptID string) (map[string]any, error) {
	path := "/mock/v1/sessions"
	if transcriptID != "" {
		path += "?transcript_id=" + transcriptID
	}
	var out map[string]any
	err := c.get(path, &out)
	return out, err
}

// GetSession fetches one replay session.
func (c *Client) GetSession(id string) (map[string]any, error) {
	var out map[string]any
	err := c.get("/mock/v1/sessions/"+id, &out)
	return out, err
}

// ResetSession resets a session cursor to zero.
func (c *Client) ResetSession(id string) (map[string]any, error) {
	var out map[string]any
	err := c.post("/mock/v1/sessions/"+id+"/reset", nil, &out)
	return out, err
}

// CloseSession closes a replay session.
func (c *Client) CloseSession(id string) (map[string]any, error) {
	var out map[string]any
	err := c.post("/mock/v1/sessions/"+id+"/close", nil, &out)
	return out, err
}

// SessionHistory lists a session's replay executions.
func (c *Client) SessionHistory(id string) (map[string]any, error) {
	var out map[string]any
	err := c.get("/mock/v1/sessions/"+id+"/history", &out)
	return out, err
}
