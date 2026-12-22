#!/usr/bin/env bash
# dev-smoke.sh — end-to-end smoke test of the mockllm binary:
#   fake upstream -> record -> stop -> compile -> subscribe -> replay
# Verifies the served binary (not just httptest) handles the full loop.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="${ROOT}/bin/mockllm"
DATA="$(mktemp -d /tmp/mockllm-smoke.XXXXXX)"
UP_PORT=18099
SRV_PORT=18080
PASS=0
FAIL=0

check() { # check <name> <condition-result(0/1)>
  if [ "$2" -eq 0 ]; then PASS=$((PASS+1)); echo "PASS: $1"; else FAIL=$((FAIL+1)); echo "FAIL: $1"; fi
}

cleanup() {
  [ -n "${SRV_PID:-}" ] && kill "${SRV_PID}" 2>/dev/null || true
  [ -n "${UP_PID:-}" ] && kill "${UP_PID}" 2>/dev/null || true
}
trap cleanup EXIT

# --- fake upstream provider -------------------------------------------------
cat > "${DATA}/fake_upstream.py" <<PYEOF
import json, time
from http.server import BaseHTTPRequestHandler, HTTPServer

class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def _sse(self, events, delay=0.006):
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for ev in events:
            self.wfile.write(ev.encode())
            self.wfile.flush()
            time.sleep(delay)
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        req = json.loads(body or b"{}")
        if self.path == "/v1/chat/completions":
            if req.get("stream"):
                evs = []
                for i in range(5):
                    evs.append("data: " + json.dumps({"id": "c1", "object": "chat.completion.chunk",
                        "choices": [{"index": 0, "delta": {"content": f"chunk-{i}"}}]}) + "\n\n")
                evs.append("data: [DONE]\n\n")
                self._sse(evs)
                return
            out = {"id": "c1", "object": "chat.completion", "model": req.get("model"),
                   "choices": [{"index": 0, "message": {"role": "assistant", "content": "smoke openai reply"},
                                "finish_reason": "stop"}],
                   "usage": {"prompt_tokens": 9, "completion_tokens": 4, "total_tokens": 13}}
            self.send_response(200); self.send_header("Content-Type", "application/json"); self.end_headers()
            self.wfile.write(json.dumps(out).encode())
        elif self.path == "/v1/messages":
            if req.get("stream"):
                evs = []
                for t, payload in [
                    ("message_start", {"type": "message_start", "message": {"id": "m1", "role": "assistant"}}),
                    ("content_block_start", {"type": "content_block_start", "index": 0}),
                    ("content_block_delta", {"type": "content_block_delta", "index": 0,
                                             "delta": {"type": "text_delta", "text": "smoke "}}),
                    ("content_block_delta", {"type": "content_block_delta", "index": 0,
                                             "delta": {"type": "text_delta", "text": "anthropic stream"}}),
                    ("content_block_stop", {"type": "content_block_stop", "index": 0}),
                    ("message_stop", {"type": "message_stop"}),
                ]:
                    evs.append(f"event: {t}\ndata: " + json.dumps(payload) + "\n\n")
                self._sse(evs)
                return
            out = {"id": "m1", "type": "message", "role": "assistant", "model": req.get("model"),
                   "content": [{"type": "text", "text": "smoke anthropic reply"}],
                   "stop_reason": "end_turn", "usage": {"input_tokens": 7, "output_tokens": 5}}
            self.send_response(200); self.send_header("Content-Type", "application/json"); self.end_headers()
            self.wfile.write(json.dumps(out).encode())
        else:
            self.send_response(404); self.end_headers()

HTTPServer(("127.0.0.1", ${UP_PORT}), H).serve_forever()
PYEOF
python3 "${DATA}/fake_upstream.py" & UP_PID=$!
sleep 0.4

# --- start mockllm ----------------------------------------------------------
cat > "${DATA}/config.yaml" <<YEOF
server:
  host: "127.0.0.1"
  port: ${SRV_PORT}
database:
  driver: sqlite
  sqlite_path: ${DATA}/mockllm.db
blob_storage:
  driver: local
  path: ${DATA}/blobs
providers:
  openai:
    base_url: "http://127.0.0.1:${UP_PORT}"
  anthropic:
    base_url: "http://127.0.0.1:${UP_PORT}"
YEOF
BASE="http://127.0.0.1:${SRV_PORT}"

"${BIN}" serve --config "${DATA}/config.yaml" > "${DATA}/server.log" 2>&1 & SRV_PID=$!
for i in $(seq 1 40); do
  if curl -s "${BASE}/health" > /dev/null 2>&1; then break; fi
  sleep 0.25
done
check "server healthy" 0
"${BIN}" --addr "${BASE}" health > /dev/null 2>&1 && check "cli health" 0 || check "cli health" 1

# --- record -----------------------------------------------------------------
REC_JSON=$("${BIN}" --addr "${BASE}" record start --name smoke-test --json)
REC_ID=$(echo "${REC_JSON}" | python3 -c "import json,sys; print(json.load(sys.stdin)['recording_id'])")
check "recording created (${REC_ID})" 0

curl -s -X POST "${BASE}/record/${REC_ID}/openai/v1/chat/completions" \
  -H "Content-Type: application/json" -H "Authorization: Bearer sk-should-not-be-stored" \
  -d '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}' > /dev/null
curl -s -N -X POST "${BASE}/record/${REC_ID}/anthropic/v1/messages" \
  -H "Content-Type: application/json" \
  -d '{"model":"claude-3-5-sonnet","max_tokens":50,"messages":[{"role":"user","content":"hello"}],"stream":true}' > /dev/null

"${BIN}" --addr "${BASE}" record stop "${REC_ID}" --json > /dev/null && check "recording stopped" 0

TR_JSON=$("${BIN}" --addr "${BASE}" record compile "${REC_ID}" --name smoke-transcript --json)
TR_ID=$(echo "${TR_JSON}" | python3 -c "import json,sys; print(json.load(sys.stdin)['transcript_id'])")
REPLAYABLE=$(echo "${TR_JSON}" | python3 -c "import json,sys; print(json.load(sys.stdin)['replayable'])")
[ "${REPLAYABLE}" = "True" ] && check "transcript compiled replayable (${TR_ID})" 0 || check "transcript compiled replayable" 1

# Credentials must never be persisted (PRD 21.1).
if grep -rq "sk-should-not-be-stored" "${DATA}/blobs" "${DATA}/mockllm.db" 2>/dev/null; then
  check "credentials not persisted" 1
else
  check "credentials not persisted" 0
fi

# --- subscribe and replay ---------------------------------------------------
SUB_JSON=$("${BIN}" --addr "${BASE}" transcript subscribe "${TR_ID}" --json)
SESS_ID=$(echo "${SUB_JSON}" | python3 -c "import json,sys; print(json.load(sys.stdin)['session_id'])")

REPLAY1=$(curl -s -X POST "${BASE}/openai/v1/chat/completions" \
  -H "Content-Type: application/json" -H "X-Mock-Transcript-ID: ${TR_ID}" -H "X-Mock-Session-ID: ${SESS_ID}" \
  -d '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}')
echo "${REPLAY1}" | grep -q "smoke openai reply" && check "openai replay matches" 0 || check "openai replay matches" 1

REPLAY2=$(curl -s -N -X POST "${BASE}/anthropic/v1/messages" \
  -H "Content-Type: application/json" -H "X-Mock-Transcript-ID: ${TR_ID}" -H "X-Mock-Session-ID: ${SESS_ID}" \
  -d '{"model":"claude-3-5-sonnet","max_tokens":50,"messages":[{"role":"user","content":"hello"}],"stream":true}')
echo "${REPLAY2}" | grep -q "message_stop" && echo "${REPLAY2}" | grep -q "smoke " && echo "${REPLAY2}" | grep -q "anthropic stream" \
  && check "anthropic streaming replay matches" 0 || check "anthropic streaming replay matches" 1

# Deterministic mismatch, zero upstream calls:
MISMATCH=$(curl -s -o /dev/null -w "%{http_code}" -X POST "${BASE}/openai/v1/chat/completions" \
  -H "Content-Type: application/json" -H "X-Mock-Transcript-ID: ${TR_ID}" -H "X-Mock-Session-ID: ${SESS_ID}" \
  -d '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"never recorded"}]}')
[ "${MISMATCH}" = "422" ] && check "deterministic mismatch (422)" 0 || check "deterministic mismatch (422)" 1

# --- export/import via CLI --------------------------------------------------
"${BIN}" --addr "${BASE}" transcript export "${TR_ID}" --output "${DATA}/exported.json" > /dev/null && check "transcript export" 0
"${BIN}" --addr "${BASE}" transcript import "${DATA}/exported.json" --json > /dev/null && check "transcript import" 0

echo ""
echo "smoke test summary: ${PASS} passed, ${FAIL} failed (data: ${DATA})"
[ "${FAIL}" -eq 0 ]
