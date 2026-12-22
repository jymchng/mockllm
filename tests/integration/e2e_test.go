package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
)

const (
	bodyOpenAI        = `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hello"}]}`
	bodyOpenAIStream  = `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hello stream"}],"stream":true}`
	bodyAnthropic     = `{"model":"claude-3-5-sonnet","max_tokens":100,"messages":[{"role":"user","content":"hi claude"}]}`
	bodyAnthropicStrm = `{"model":"claude-3-5-sonnet","max_tokens":100,"messages":[{"role":"user","content":"hi claude stream"}],"stream":true}`
)

// recordStandardWorkflow drives the four canonical interactions through the
// recording proxy and returns the compiled transcript + first session.
func recordStandardWorkflow(t *testing.T, e *env) (recID, trID, sessA string) {
	t.Helper()
	base := e.baseURL()

	rec := admin(t, base, "POST", "/mock/v1/recordings", map[string]any{"name": "e2e-workflow"}, http.StatusCreated)
	recID, _ = rec["recording_id"].(string)
	if recID == "" {
		t.Fatal("missing recording_id")
	}
	proxyOpenAI := base + "/record/" + recID + "/openai/v1/chat/completions"
	proxyAnthropic := base + "/record/" + recID + "/anthropic/v1/messages"

	status, _, body := req(t, "POST", proxyOpenAI, map[string]string{"Content-Type": "application/json", "Authorization": "Bearer sk-live-key"}, []byte(bodyOpenAI))
	if status != 200 {
		t.Fatalf("record openai: status %d body %s", status, body)
	}
	if !strings.Contains(string(body), "recorded openai reply") {
		t.Fatalf("record openai: unexpected body %s", body)
	}

	status, _, body = req(t, "POST", proxyOpenAI, map[string]string{"Content-Type": "application/json"}, []byte(bodyOpenAIStream))
	if status != 200 || !strings.Contains(string(body), "data: [DONE]") {
		t.Fatalf("record openai stream: status %d body %s", status, body)
	}

	status, _, body = req(t, "POST", proxyAnthropic, map[string]string{"Content-Type": "application/json", "X-Api-Key": "ak-live"}, []byte(bodyAnthropic))
	if status != 200 || !strings.Contains(string(body), "recorded anthropic reply") {
		t.Fatalf("record anthropic: status %d body %s", status, body)
	}

	status, _, body = req(t, "POST", proxyAnthropic, map[string]string{"Content-Type": "application/json"}, []byte(bodyAnthropicStrm))
	if status != 200 || !strings.Contains(string(body), "message_stop") {
		t.Fatalf("record anthropic stream: status %d body %s", status, body)
	}

	if hits := e.upstream.total(); hits != 4 {
		t.Fatalf("expected 4 upstream hits after recording, got %d", hits)
	}

	stopped := admin(t, base, "POST", "/mock/v1/recordings/"+recID+"/stop", nil, http.StatusOK)
	if dbgInts, ok := admin(t, base, "GET", "/mock/v1/recordings/"+recID+"/interactions", nil, http.StatusOK)["items"].([]any); ok {
		for _, it := range dbgInts {
			m := it.(map[string]any)
			t.Logf("DBG interaction seq=%v provider=%v path=%v streaming=%v capture=%v", m["sequence"], m["provider"], m["path"], m["is_streaming"], m["capture_status"])
		}
	}
	if got := stopped["status"]; got != "stopped" {
		t.Fatalf("recording status = %v, want stopped", got)
	}
	if got := stopped["interaction_count"]; got != float64(4) {
		t.Fatalf("interaction_count = %v, want 4", got)
	}

	compiled := admin(t, base, "POST", "/mock/v1/recordings/"+recID+"/compile",
		map[string]any{"name": "e2e-transcript", "include_streaming": true, "include_errors": true, "validate_replayability": true},
		http.StatusOK)
	trID, _ = compiled["transcript_id"].(string)
	if trID == "" {
		t.Fatal("missing transcript_id")
	}
	if got := compiled["replayable"]; got != true {
		t.Fatalf("compiled transcript replayable = %v (response %+v)", got, compiled)
	}
	if hits := e.upstream.total(); hits != 4 {
		t.Fatalf("compile must not contact upstream, hits = %d", hits)
	}

	subA := admin(t, base, "POST", "/mock/v1/transcripts/"+trID+"/subscribe", nil, http.StatusCreated)
	subB := admin(t, base, "POST", "/mock/v1/transcripts/"+trID+"/subscribe", nil, http.StatusCreated)
	sessA, _ = subA["session_id"].(string)
	sessB, _ := subB["session_id"].(string)
	if sessA == "" || sessB == "" || sessA == sessB {
		t.Fatalf("subscriptions must create independent sessions: %q vs %q", sessA, sessB)
	}
	return recID, trID, sessA
}

func TestRecordAndReplayE2E(t *testing.T) {
	e := newEnv(t)
	base := e.baseURL()
	_, trID, sessA := recordStandardWorkflow(t, e)

	hitsBefore := e.upstream.total()

	// Replay OpenAI non-streaming: byte-for-byte identical response.
	status, hdr, body := req(t, "POST", base+"/openai/v1/chat/completions", replayHeaders(trID, sessA), []byte(bodyOpenAI))
	if status != 200 {
		t.Fatalf("replay openai: status %d body %s", status, body)
	}
	if hdr.Get("X-Mock-Replay") != "true" {
		t.Fatal("replayed responses must carry X-Mock-Replay")
	}
	if !strings.Contains(string(body), "recorded openai reply") || !strings.Contains(string(body), `"chatcmpl-test"`) {
		t.Fatalf("replayed openai body mismatch: %s", body)
	}

	// Replay OpenAI streaming: identical event sequence.
	status, _, body = req(t, "POST", base+"/openai/v1/chat/completions", replayHeaders(trID, sessA), []byte(bodyOpenAIStream))
	if status != 200 {
		t.Fatalf("replay openai stream: status %d", status)
	}
	// Re-record the stream for comparison via direct upstream fetch.
	_, _, upstreamStream := req(t, "POST", e.upstream.srv.URL+"/v1/chat/completions", map[string]string{"Content-Type": "application/json"}, []byte(bodyOpenAIStream))
	replayed := sseEvents(t, string(body))
	upstreamEv := sseEvents(t, string(upstreamStream))
	if len(replayed) != 6 {
		t.Fatalf("expected 6 SSE events in replay, got %d: %v", len(replayed), replayed)
	}
	for i := range upstreamEv {
		if replayed[i] != upstreamEv[i] {
			t.Fatalf("SSE event %d mismatch:\nreplay:   %q\nexpected: %q", i, replayed[i], upstreamEv[i])
		}
	}

	// Replay Anthropic non-streaming + streaming.
	status, _, body = req(t, "POST", base+"/anthropic/v1/messages", replayHeaders(trID, sessA), []byte(bodyAnthropic))
	if status != 200 || !strings.Contains(string(body), "recorded anthropic reply") {
		t.Fatalf("replay anthropic: status %d body %s", status, body)
	}
	status, _, body = req(t, "POST", base+"/anthropic/v1/messages", replayHeaders(trID, sessA), []byte(bodyAnthropicStrm))
	if status != 200 || !strings.Contains(string(body), "message_stop") {
		t.Fatalf("replay anthropic stream: status %d body %s", status, body)
	}
	if !strings.Contains(string(body), "recorded ") || !strings.Contains(string(body), "anthropic stream") {
		t.Fatalf("anthropic stream delta content missing: %s", body)
	}

	// Zero upstream calls during replay.
	if hits := e.upstream.total(); hits != hitsBefore+1 {
		t.Fatalf("replay must make zero upstream calls; hits %d -> %d", hitsBefore, e.upstream.total())
	}

	// Session A consumed four interactions; the cursor is the next
	// expected sequence (last recorded sequence + 1).
	sess := admin(t, base, "GET", "/mock/v1/sessions/"+sessA, nil, http.StatusOK)
	if got := sess["cursor"]; got != float64(5) {
		t.Fatalf("session cursor = %v, want 5", got)
	}

	// Mismatch: unknown request must fail deterministically, no upstream.
	status, _, body = req(t, "POST", base+"/openai/v1/chat/completions", replayHeaders(trID, sessA),
		[]byte(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"never recorded"}]}`))
	if status != 422 {
		t.Fatalf("mismatch status = %d, want 422; body %s", status, body)
	}
	var errResp struct {
		Error struct {
			Code             string `json:"code"`
			ExpectedSequence any    `json:"expected_sequence"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &errResp); err != nil || errResp.Error.Code != "REPLAY_MISMATCH" {
		t.Fatalf("mismatch error shape: %v %s", err, body)
	}
	if got := errResp.Error.ExpectedSequence; got != float64(6) {
		t.Fatalf("expected_sequence = %v, want 6", got)
	}
	if hits := e.upstream.total(); hits != hitsBefore+1 {
		t.Fatalf("mismatch must not call upstream")
	}

	// Reset: cursor returns to zero and the same first request replays again.
	admin(t, base, "POST", "/mock/v1/sessions/"+sessA+"/reset", nil, http.StatusOK)
	status, _, body = req(t, "POST", base+"/openai/v1/chat/completions", replayHeaders(trID, sessA), []byte(bodyOpenAI))
	if status != 200 || !strings.Contains(string(body), "recorded openai reply") {
		t.Fatalf("replay after reset: status %d body %s", status, body)
	}
}

func TestSessionIsolationAndConcurrency(t *testing.T) {
	e := newEnv(t)
	base := e.baseURL()

	rec := admin(t, base, "POST", "/mock/v1/recordings", map[string]any{"name": "concurrency"}, http.StatusCreated)
	recID := rec["recording_id"].(string)

	// Record five distinct interactions.
	bodies := make([]string, 5)
	for i := 0; i < 5; i++ {
		bodies[i] = fmt.Sprintf(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"msg-%d"}]}`, i)
		status, _, body := req(t, "POST", base+"/record/"+recID+"/openai/v1/chat/completions",
			map[string]string{"Content-Type": "application/json"}, []byte(bodies[i]))
		if status != 200 {
			t.Fatalf("record interaction %d: status %d body %s", i, status, body)
		}
	}
	admin(t, base, "POST", "/mock/v1/recordings/"+recID+"/stop", nil, http.StatusOK)
	compiled := admin(t, base, "POST", "/mock/v1/recordings/"+recID+"/compile", map[string]any{"name": "concurrent-transcript"}, http.StatusOK)
	trID := compiled["transcript_id"].(string)

	subA := admin(t, base, "POST", "/mock/v1/transcripts/"+trID+"/subscribe", nil, http.StatusCreated)["session_id"].(string)
	subB := admin(t, base, "POST", "/mock/v1/transcripts/"+trID+"/subscribe", nil, http.StatusCreated)["session_id"].(string)

	hitsBefore := e.upstream.total()

	// Session A replays the five interactions strictly in recorded order.
	for i := 0; i < 5; i++ {
		status, _, respBody := req(t, "POST", base+"/openai/v1/chat/completions", replayHeaders(trID, subA), []byte(bodies[i]))
		if status != 200 {
			t.Fatalf("session A replay %d: status %d: %s", i, status, respBody)
		}
	}

	// Session B fires ten concurrent replays of the SAME first request:
	// determinism requires exactly one success and nine mismatches, and
	// the cursor must advance exactly once (no double consumption).
	var wg sync.WaitGroup
	results := make([]int, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			status, _, _ := req(t, "POST", base+"/openai/v1/chat/completions", replayHeaders(trID, subB), []byte(bodies[0]))
			results[idx] = status
		}(i)
	}
	wg.Wait()
	okCount, mismatchCount := 0, 0
	for _, st := range results {
		switch st {
		case 200:
			okCount++
		case 422:
			mismatchCount++
		default:
			t.Fatalf("unexpected replay status %d", st)
		}
	}
	if okCount != 1 || mismatchCount != 9 {
		t.Fatalf("concurrent same-request replay: ok=%d mismatch=%d, want 1/9", okCount, mismatchCount)
	}

	if hits := e.upstream.total(); hits != hitsBefore {
		t.Fatalf("concurrent replay must make zero upstream calls: %d -> %d", hitsBefore, hits)
	}

	s := admin(t, base, "GET", "/mock/v1/sessions/"+subA, nil, http.StatusOK)
	if got := s["cursor"]; got != float64(6) {
		t.Fatalf("session A cursor = %v, want 6", got)
	}
	s = admin(t, base, "GET", "/mock/v1/sessions/"+subB, nil, http.StatusOK)
	if got := s["cursor"]; got != float64(2) {
		t.Fatalf("session B cursor = %v, want 2", got)
	}
	hist := admin(t, base, "GET", "/mock/v1/sessions/"+subB+"/history", nil, http.StatusOK)
	items := hist["items"].([]any)
	matched := 0
	for _, item := range items {
		m := item.(map[string]any)
		if m["status"] == "matched" {
			matched++
		}
	}
	if matched != 1 {
		t.Fatalf("session B matched executions = %d, want exactly 1 (cursor safety)", matched)
	}
}

func TestSyntheticModelsAndCountTokens(t *testing.T) {
	e := newEnv(t)
	base := e.baseURL()
	_, trID, sessA := recordStandardWorkflow(t, e)
	hitsBefore := e.upstream.total()

	// OpenAI models: no recorded interaction -> deterministic synthetic list.
	status, hdr, body := req(t, "GET", base+"/openai/v1/models", replayHeaders(trID, sessA), nil)
	if status != 200 {
		t.Fatalf("synthetic openai models status %d: %s", status, body)
	}
	if hdr.Get("X-Mock-Synthetic") != "true" {
		t.Fatal("synthetic responses must be marked X-Mock-Synthetic")
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil || len(list.Data) == 0 || list.Data[0].ID != "gpt-4o-mini" {
		t.Fatalf("synthetic model list mismatch: %s", body)
	}

	// Anthropic count_tokens: synthetic deterministic estimate.
	status, hdr, body = req(t, "POST", base+"/anthropic/v1/messages/count_tokens", replayHeaders(trID, sessA), []byte(bodyAnthropic))
	if status != 200 {
		t.Fatalf("synthetic count_tokens status %d: %s", status, body)
	}
	if hdr.Get("X-Mock-Synthetic") != "true" {
		t.Fatal("synthetic count_tokens must be marked")
	}
	var cnt struct {
		InputTokens int64 `json:"input_tokens"`
	}
	if err := json.Unmarshal(body, &cnt); err != nil || cnt.InputTokens <= 0 {
		t.Fatalf("count_tokens estimate invalid: %s", body)
	}
	if hits := e.upstream.total(); hits != hitsBefore {
		t.Fatal("synthetic endpoints must not call upstream")
	}
}

func TestImportExportIdempotent(t *testing.T) {
	e := newEnv(t)
	base := e.baseURL()
	_, trID, _ := recordStandardWorkflow(t, e)

	status, _, exported := req(t, "GET", base+"/mock/v1/transcripts/"+trID+"/export", nil, nil)
	if status != 200 {
		t.Fatalf("export status %d", status)
	}

	// Re-import with preserved ID is idempotent.
	status, _, body := req(t, "POST", base+"/mock/v1/transcripts/import", nil, exported)
	if status != 201 {
		t.Fatalf("idempotent import status %d: %s", status, body)
	}
	var meta map[string]any
	_ = json.Unmarshal(body, &meta)
	if meta["id"] != trID {
		t.Fatalf("idempotent import changed the transcript ID: %v vs %s", meta["id"], trID)
	}

	// Import with a fresh ID creates a new transcript.
	status, _, body = req(t, "POST", base+"/mock/v1/transcripts/import?preserve_ids=false", nil, exported)
	if status != 201 {
		t.Fatalf("fresh import status %d: %s", status, body)
	}
	var meta2 map[string]any
	_ = json.Unmarshal(body, &meta2)
	if meta2["id"] == trID {
		t.Fatal("fresh import must assign a new transcript ID")
	}
	if meta2["interaction_count"] != float64(4) || meta2["replayable"] != true {
		t.Fatalf("fresh import metadata mismatch: %v", meta2)
	}

	// Tampering with content must be detected by hash verification.
	var doc map[string]any
	_ = json.Unmarshal(exported, &doc)
	if tr, ok := doc["transcript"].(map[string]any); ok {
		tr["name"] = "tampered"
	}
	tampered, _ := json.Marshal(doc)
	status, _, body = req(t, "POST", base+"/mock/v1/transcripts/import", nil, tampered)
	if status == 201 {
		t.Fatalf("tampered transcript import must fail hash verification: %s", body)
	}
}

func TestRestartPersistence(t *testing.T) {
	e := newEnv(t)
	base := e.baseURL()

	// Leave a recording active across restart.
	rec2 := admin(t, base, "POST", "/mock/v1/recordings", map[string]any{"name": "abandoned"}, http.StatusCreated)
	recID2 := rec2["recording_id"].(string)

	_, trID, sessA := recordStandardWorkflow(t, e)

	// Consume the first interaction before restart.
	status, _, _ := req(t, "POST", base+"/openai/v1/chat/completions", replayHeaders(trID, sessA), []byte(bodyOpenAI))
	if status != 200 {
		t.Fatal("pre-restart replay failed")
	}
	e.restart(t)
	base = e.baseURL()

	// Transcripts survive the restart.
	meta := admin(t, base, "GET", "/mock/v1/transcripts/"+trID, nil, http.StatusOK)
	if meta["replayable"] != true {
		t.Fatal("transcript must survive restart")
	}

	// Session cursors survive the restart: next expected interaction is #2.
	status, _, body := req(t, "POST", base+"/anthropic/v1/messages", replayHeaders(trID, sessA), []byte(bodyAnthropic))
	if status != 200 || !bytes.Contains(body, []byte("recorded anthropic reply")) {
		t.Fatalf("post-restart replay: status %d body %s", status, body)
	}
	sess := admin(t, base, "GET", "/mock/v1/sessions/"+sessA, nil, http.StatusOK)
	if got := sess["cursor"]; got != float64(4) {
		t.Fatalf("post-restart cursor = %v, want 4 (consumed seq 1 and 3)", got)
	}

	// The abandoned recording must be identifiable as incomplete.
	r := admin(t, base, "GET", "/mock/v1/recordings/"+recID2, nil, http.StatusOK)
	if got := r["status"]; got != "incomplete" {
		t.Fatalf("interrupted recording status = %v, want incomplete", got)
	}
}

func TestReplayRequiresTranscriptHeader(t *testing.T) {
	e := newEnv(t)
	base := e.baseURL()
	hitsBefore := e.upstream.total()

	status, _, body := req(t, "POST", base+"/openai/v1/chat/completions",
		map[string]string{"Content-Type": "application/json"}, []byte(bodyOpenAI))
	if status != 400 {
		t.Fatalf("expected 400 without transcript header, got %d: %s", status, body)
	}
	if !strings.Contains(string(body), "MISSING_TRANSCRIPT_HEADER") {
		t.Fatalf("structured error must explain subscription flow: %s", body)
	}
	if hits := e.upstream.total(); hits != hitsBefore {
		t.Fatal("no-header requests must never reach upstream")
	}
}

func TestStoppedRecordingRejectsTraffic(t *testing.T) {
	e := newEnv(t)
	base := e.baseURL()
	rec := admin(t, base, "POST", "/mock/v1/recordings", map[string]any{"name": "stopcheck"}, http.StatusCreated)
	recID := rec["recording_id"].(string)
	admin(t, base, "POST", "/mock/v1/recordings/"+recID+"/stop", nil, http.StatusOK)

	status, _, body := req(t, "POST", base+"/record/"+recID+"/openai/v1/chat/completions",
		map[string]string{"Content-Type": "application/json"}, []byte(bodyOpenAI))
	if status != 409 {
		t.Fatalf("stopped recording must reject interactions with 409, got %d: %s", status, body)
	}
	if !strings.Contains(string(body), "RECORDING_STOPPED") {
		t.Fatalf("structured error expected: %s", body)
	}
}

func TestHealthAndMetricsEndpoints(t *testing.T) {
	e := newEnv(t)
	base := e.baseURL()

	status, _, body := req(t, "GET", base+"/health", nil, nil)
	if status != 200 || !strings.Contains(string(body), "ok") {
		t.Fatalf("/health: %d %s", status, body)
	}
	status, _, _ = req(t, "GET", base+"/health/live", nil, nil)
	if status != 200 {
		t.Fatalf("/health/live: %d", status)
	}
	status, _, body = req(t, "GET", base+"/health/ready", nil, nil)
	if status != 200 || !strings.Contains(string(body), "ready") {
		t.Fatalf("/health/ready: %d %s", status, body)
	}
	status, _, body = req(t, "GET", base+"/metrics", nil, nil)
	if status != 200 || !strings.Contains(string(body), "mockllm_http_requests_total") {
		t.Fatalf("/metrics: %d %s", status, body)
	}
}

func TestRecordingProxyUnknownProvider(t *testing.T) {
	e := newEnv(t)
	base := e.baseURL()
	rec := admin(t, base, "POST", "/mock/v1/recordings", map[string]any{"name": "providercheck"}, http.StatusCreated)
	recID := rec["recording_id"].(string)
	status, _, body := req(t, "POST", base+"/record/"+recID+"/bogus/v1/chat", nil, []byte("{}"))
	if status != 400 {
		t.Fatalf("unknown provider must 400, got %d: %s", status, body)
	}
}

func TestEmbeddingsReplay(t *testing.T) {
	e := newEnv(t)
	base := e.baseURL()
	rec := admin(t, base, "POST", "/mock/v1/recordings", map[string]any{"name": "embeddings"}, http.StatusCreated)
	recID := rec["recording_id"].(string)
	reqBody := `{"model":"text-embedding-test","input":"hello"}`
	status, _, body := req(t, "POST", base+"/record/"+recID+"/openai/v1/embeddings",
		map[string]string{"Content-Type": "application/json"}, []byte(reqBody))
	if status != 200 {
		t.Fatalf("record embeddings: %d %s", status, body)
	}
	admin(t, base, "POST", "/mock/v1/recordings/"+recID+"/stop", nil, http.StatusOK)
	compiled := admin(t, base, "POST", "/mock/v1/recordings/"+recID+"/compile", map[string]any{"name": "embed-transcript"}, http.StatusOK)
	trID := compiled["transcript_id"].(string)
	dbgStatus, _, dbg := req(t, "GET", base+"/mock/v1/transcripts/"+trID+"/export", nil, nil)
	_ = dbgStatus
	t.Logf("TRANSCRIPT EXPORT: %s", dbg)
	sess := admin(t, base, "POST", "/mock/v1/transcripts/"+trID+"/subscribe", nil, http.StatusCreated)["session_id"].(string)

	status, _, body = req(t, "POST", base+"/openai/v1/embeddings", replayHeaders(trID, sess), []byte(reqBody))
	if status != 200 || !strings.Contains(string(body), "text-embedding-test") {
		t.Fatalf("replay embeddings: %d %s", status, body)
	}
}
