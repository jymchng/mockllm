// Package integration contains end-to-end tests exercising the full
// MockLLM loop: record -> stop -> compile -> subscribe -> replay, across
// OpenAI and Anthropic compatible endpoints, including streaming,
// concurrency, import/export, and restart persistence.
package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jymchng/mockllm/internal/app"
	"github.com/jymchng/mockllm/internal/config"
	"github.com/jymchng/mockllm/internal/sse"
)

// fakeProvider is a deterministic stand-in for real LLM providers with hit
// counting so tests can assert that replay makes zero upstream calls.
type fakeProvider struct {
	srv  *httptest.Server
	mu   sync.Mutex
	hits map[string]int
}

func (f *fakeProvider) hit(path string) {
	f.mu.Lock()
	f.hits[path]++
	f.mu.Unlock()
}

func (f *fakeProvider) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

func (f *fakeProvider) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, v := range f.hits {
		n += v
	}
	return n
}

func newFakeProvider() *fakeProvider {
	f := &fakeProvider{hits: map[string]int{}}
	mux := http.NewServeMux()

	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		f.hit("/v1/chat/completions")
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			for i := 0; i < 5; i++ {
				chunk := map[string]any{
					"id": "chatcmpl-test", "object": "chat.completion.chunk",
					"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"content": fmt.Sprintf("chunk-%d", i)}}},
				}
				b, _ := json.Marshal(chunk)
				fmt.Fprintf(w, "data: %s\n\n", b)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				time.Sleep(8 * time.Millisecond)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "upstream-openai-123")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-test", "object": "chat.completion", "model": req.Model,
			"choices": []any{map[string]any{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": "recorded openai reply"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
	})

	mux.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		f.hit("/v1/messages")
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			events := []map[string]any{
				{"type": "message_start", "message": map[string]any{"id": "msg-test", "role": "assistant"}},
				{"type": "content_block_start", "index": 0},
				{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "recorded "}},
				{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "anthropic stream"}},
				{"type": "content_block_stop", "index": 0},
				{"type": "message_stop"},
			}
			for _, ev := range events {
				b, _ := json.Marshal(ev)
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev["type"], b)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				time.Sleep(6 * time.Millisecond)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg-test", "type": "message", "role": "assistant", "model": req.Model,
			"content":     []any{map[string]any{"type": "text", "text": "recorded anthropic reply"}},
			"stop_reason": "end_turn",
			"usage":       map[string]any{"input_tokens": 12, "output_tokens": 8},
		})
	})

	mux.HandleFunc("/v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		f.hit("/v1/embeddings")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data":   []any{map[string]any{"object": "embedding", "index": 0, "embedding": []float64{0.1, 0.2, 0.3}}},
			"model":  "text-embedding-test",
		})
	})

	f.srv = httptest.NewServer(mux)
	return f
}

// env bundles a running app, its test HTTP server, and the fake upstream.
type env struct {
	upstream *fakeProvider
	cfg      *config.Config
	app      *app.App
	ts       *httptest.Server
	dir      string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{upstream: newFakeProvider()}
	t.Cleanup(e.upstream.srv.Close)
	e.start(t)
	return e
}

func (e *env) start(t *testing.T) {
	t.Helper()
	if e.dir == "" {
		// Deterministic data dir (kept after the run) so failures can be
		// inspected; wiped at the start of each run.
		e.dir = "/tmp/mockllm-test-data"
		_ = os.RemoveAll(e.dir)
	}
	cfg := config.Defaults()
	cfg.Observability.LogLevel = "debug"
	cfg.Observability.Logging = true
	cfg.Database.Driver = config.DriverSQLite
	cfg.Database.SQLitePath = filepath.Join(e.dir, "mockllm.db")
	cfg.BlobStorage.Path = filepath.Join(e.dir, "blobs")
	cfg.Server.ShutdownTimeout = 10 * time.Second
	openaiCfg := cfg.Providers["openai"]
	openaiCfg.BaseURL = e.upstream.srv.URL
	cfg.Providers["openai"] = openaiCfg
	anthropicCfg := cfg.Providers["anthropic"]
	anthropicCfg.BaseURL = e.upstream.srv.URL
	cfg.Providers["anthropic"] = anthropicCfg
	a, err := app.New(cfg)
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	e.cfg = cfg
	e.app = a
	e.ts = httptest.NewServer(a.Router)
	t.Cleanup(e.ts.Close)
}

// restart closes the current app and reopens it over the same data
// directory, simulating a process restart.
func (e *env) restart(t *testing.T) {
	t.Helper()
	if err := e.app.Close(); err != nil {
		t.Fatalf("app.Close: %v", err)
	}
	e.ts.Close()
	e.start(t)
}

func (e *env) baseURL() string { return e.ts.URL }

func req(t *testing.T, method, url string, headers map[string]string, body []byte) (int, http.Header, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		rd = strings.NewReader(string(body))
	}
	httpReq, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, b
}

// admin performs an administrative API request and decodes the JSON body.
func admin(t *testing.T, base, method, path string, body any, wantStatus int) map[string]any {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	status, _, b := req(t, method, base+path, nil, raw)
	if status != wantStatus {
		t.Fatalf("%s %s: status %d, want %d; body: %s", method, path, status, wantStatus, string(b))
	}
	var out map[string]any
	if len(b) > 0 {
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("%s %s: invalid JSON: %v", method, path, err)
		}
	}
	return out
}

func replayHeaders(transcriptID, sessionID string) map[string]string {
	return map[string]string{
		"X-Mock-Transcript-ID": transcriptID,
		"X-Mock-Session-ID":    sessionID,
		"Content-Type":         "application/json",
	}
}

func sseEvents(t *testing.T, raw string) []string {
	t.Helper()
	events, rest := sse.Extract(raw)
	if strings.TrimSpace(rest) != "" {
		events = append(events, sse.ParseEvent(rest))
	}
	out := make([]string, 0, len(events))
	for _, ev := range events {
		out = append(out, ev.Raw)
	}
	return out
}
