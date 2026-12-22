<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="assets/logo-light.svg">
  <img alt="MockLLM logo" src="assets/logo-light.svg" width="460">
</picture>

# MockLLM

**Deterministic LLM mock server, recording & transcript replay platform**

Record real OpenAI and Anthropic traffic once, then replay the exact responses offline, streaming included.

[![CI](https://github.com/jymchng/mockllm/actions/workflows/ci.yml/badge.svg)](https://github.com/jymchng/mockllm/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/jymchng/mockllm?style=flat-square)](https://github.com/jymchng/mockllm/releases)
[![Docker](https://github.com/jymchng/mockllm/actions/workflows/docker.yml/badge.svg)](https://github.com/jymchng/mockllm/actions/workflows/docker.yml)
[![License](https://img.shields.io/github/license/jymchng/mockllm?style=flat-square&color=6442D6)](LICENSE)
[![Go version](https://img.shields.io/github/go-mod/go-version/jymchng/mockllm?style=flat-square&logo=go&logoColor=white)](go.mod)
[![Top language](https://img.shields.io/github/languages/top/jymchng/mockllm?style=flat-square&color=6442D6)](https://github.com/jymchng/mockllm)
[![Last commit](https://img.shields.io/github/last-commit/jymchng/mockllm?style=flat-square)](https://github.com/jymchng/mockllm/commits/main)
[![Repo size](https://img.shields.io/github/repo-size/jymchng/mockllm?style=flat-square)](https://github.com/jymchng/mockllm)
[![Stars](https://img.shields.io/github/stars/jymchng/mockllm?style=flat-square&logo=github)](https://github.com/jymchng/mockllm/stargazers)
[![Forks](https://img.shields.io/github/forks/jymchng/mockllm?style=flat-square&logo=github)](https://github.com/jymchng/mockllm/forks)
[![Issues](https://img.shields.io/github/issues/jymchng/mockllm?style=flat-square)](https://github.com/jymchng/mockllm/issues)
[![Pull requests](https://img.shields.io/github/issues-pr/jymchng/mockllm?style=flat-square)](https://github.com/jymchng/mockllm/pulls)
[![PRs welcome](https://img.shields.io/badge/PRs-welcome-2EA44F?style=flat-square)](https://github.com/jymchng/mockllm/pulls)

[![API: OpenAI compatible](https://img.shields.io/badge/API-OpenAI_compatible-412991?style=flat-square)](#features)
[![API: Anthropic compatible](https://img.shields.io/badge/API-Anthropic_compatible-D97757?style=flat-square&logo=anthropic&logoColor=white)](#features)
[![replay: deterministic](https://img.shields.io/badge/replay-deterministic-6442D6?style=flat-square)](#replay-matching)
[![streaming: SSE](https://img.shields.io/badge/streaming-SSE-6442D6?style=flat-square)](#features)
[![match modes: 4](https://img.shields.io/badge/match_modes-4-6442D6?style=flat-square)](#replay-matching)
[![upstream calls on replay: 0 by default](https://img.shields.io/badge/upstream_calls_on_replay-0_by_default-D92D4A?style=flat-square)](#configuration)

[![storage: SQLite](https://img.shields.io/badge/storage-SQLite-003B57?style=flat-square&logo=sqlite&logoColor=white)](#storage-backends)
[![storage: PostgreSQL](https://img.shields.io/badge/storage-PostgreSQL-4169E1?style=flat-square&logo=postgresql&logoColor=white)](#storage-backends)
[![CGO: not required](https://img.shields.io/badge/CGO-not_required-00ADD8?style=flat-square&logo=go&logoColor=white)](#storage-backends)
[![CLI: Cobra](https://img.shields.io/badge/CLI-Cobra-00ADD8?style=flat-square&logo=go&logoColor=white)](#cli)
[![metrics: Prometheus](https://img.shields.io/badge/metrics-Prometheus-E6522C?style=flat-square&logo=prometheus&logoColor=white)](internal/observability)
[![spec: OpenAPI](https://img.shields.io/badge/spec-OpenAPI-6BA539?style=flat-square&logo=openapiinitiative&logoColor=white)](api/openapi.yaml)

[Quickstart](#quickstart) · [Architecture](#architecture) · [Replay matching](#replay-matching) · [Configuration](#configuration) · [CLI](#cli) · [OpenAPI spec](api/openapi.yaml)

</div>

MockLLM is a self-hosted, API-compatible mock server for OpenAI and Anthropic
SDKs. Point your application at MockLLM while it transparently proxies real
provider traffic and records every interaction; then compile the recording
into a reusable **transcript** and replay those exact responses
deterministically — streaming included — without ever contacting the original
provider again.

**Core promise: record once, replay deterministically, and never require the
original LLM provider during replay.**

- Primary language: Go 1.26+
- API compatibility: OpenAI + Anthropic
- Deployment: standalone binary, Docker, Docker Compose, Kubernetes-ready
- Storage: SQLite (default, pure Go, no CGO), PostgreSQL (pgx), in-memory

---

## Features

- **OpenAI-compatible endpoints** — `/openai/v1/chat/completions` (streaming
  and non-streaming), `/openai/v1/models`, `/openai/v1/responses`,
  `/openai/v1/embeddings`.
- **Anthropic-compatible endpoints** — `/anthropic/v1/messages` (streaming and
  non-streaming), `/anthropic/v1/messages/count_tokens`, `/anthropic/v1/models`.
- **Transparent recording proxy** — capture requests, responses, headers,
  SSE events (with per-event timing), and transport errors without altering
  application-visible payloads.
- **Canonical transcripts** — immutable, content-hashed, versioned; portable
  export/import without the original recording database.
- **Deterministic replay** — strict/normalized/ordered/keyed matching modes,
  byte-exact response bodies, replayed SSE events in recorded order, optional
  recorded-timing playback with a configurable speed multiplier.
- **Independent replay sessions** — every subscription gets its own cursor;
  concurrent requests are safe via compare-and-swap cursor advancement.
- **Administrative API + CLI** — manage recordings, transcripts, sessions,
  execution history; JSON output mode; meaningful exit codes.
- **Observability** — structured `log/slog` logging, Prometheus metrics on
  `/metrics`, health/liveness/readiness endpoints.
- **Security** — credentials never persisted; configurable header and
  JSON-path body redaction; tenant field on all records.

## Install

Each version tag publishes binaries for Linux, macOS and Windows (amd64 and arm64) on the
[releases page](https://github.com/jymchng/mockllm/releases), with SHA-256 checksums. Or install with Go:

Requires Go 1.26+. This installs `mockllm` into `$(go env GOPATH)/bin`:

```bash
go install github.com/jymchng/mockllm/cmd/mockllm@latest
mockllm serve                  # built-in defaults, SQLite storage in ./data
```

## Quickstart

Build and run:

```bash
make build
./bin/mockllm serve            # default config: configs/config.yaml, SQLite storage
```

### 1. Record

```bash
./bin/mockllm record start --name checkout-agent-test
```

The response includes proxy URLs. Configure your application exactly as you
would for the real provider — just change the base URL:

```text
OpenAI:    OPENAI_BASE_URL=http://localhost:8080/record/rec_xxx/openai/v1
Anthropic: ANTHROPIC_BASE_URL=http://localhost:8080/record/rec_xxx/anthropic
```

Run your application workflow. MockLLM forwards every request to the real
provider, captures the exchange, and persists it asynchronously.

### 2. Stop and compile

```bash
./bin/mockllm record stop rec_xxx
./bin/mockllm record compile rec_xxx --name checkout-agent-transcript
```

Compiling produces an immutable transcript (`tr_xxx`) with a content hash and
a replayability verdict.

### 3. Subscribe and replay

```bash
./bin/mockllm transcript subscribe tr_xxx
```

Point your application at the replay base URLs and attach the transcript:

```text
OpenAI:    OPENAI_BASE_URL=http://localhost:8080/openai/v1
Anthropic: ANTHROPIC_BASE_URL=http://localhost:8080/anthropic

Headers:  X-Mock-Transcript-ID: tr_xxx
          X-Mock-Session-ID: sess_xxx
```

Every matching request now returns the recorded response — byte-identical
bodies, identical SSE event streams, zero upstream calls. Requests that do
not match return a deterministic `REPLAY_MISMATCH` error (HTTP 422) that
names the expected sequence number; they never silently fall back to the
provider.

Omitting `X-Mock-Session-ID` resolves (or creates) an automatic default
session per transcript. Each subscription is an isolated cursor: advancing
one session never affects another.

## Architecture

```text
            CLIENT APPLICATIONS
                     |
        OpenAI SDK / Anthropic SDK
                     |
        +------------+------------+
        |                         |
  /record/{id}/{p}/...     /openai/... /anthropic/...
   RECORDING PROXY           REPLAY ADAPTERS
        |                         |
  RECORD ENGINE             REPLAY ENGINE
  (capture + queue)    (match + execute + cursors)
        |                         |
        +------------+------------+
                     |
              STORAGE LAYER
         +-----------+-----------+
         |                       |
   SQLite / PostgreSQL      Blob storage
   metadata + cursors      bodies + SSE + canonical JSON
```

- **Recording and replay are independent engines** that share one canonical
  transcript representation.
- Raw response bytes are authoritative for replay (`body_raw` is stored next
  to the normalized form for inspection).
- Large payloads (request/response bodies, raw stream events, canonical
  transcripts) live in blob storage; PostgreSQL/SQLite keeps metadata, hashes,
  and cursor state.

## Replay matching

Default mode is **strict**: the normalized canonical request
(provider, method, path, query, headers, body) must equal the recorded one.
Credentials, transport headers, `X-Mock-*` control headers, and volatile IDs
are always excluded. Additional modes:

| Mode | Behavior |
|---|---|
| `strict` | Exact canonical request match (default) |
| `normalized` | Also ignore configured `replay.matching.ignored_headers` and `ignored_json_paths` |
| `ordered` | Take the next interaction by sequence (with provider/method/path sanity check) |
| `keyed` | Match by explicit interaction key (`X-Mock-Interaction-Key`) |

Per-request override: `X-Mock-Match-Mode`. Streaming playback honors
`replay.preserve_stream_timing` and a per-request
`X-Mock-Speed-Multiplier` (e.g. `2.0` replays twice as fast).

Synthetic fallbacks (marked `X-Mock-Synthetic`): `GET .../models` returns a
model list derived from the transcript when the models endpoint was never
recorded; `count_tokens` returns a deterministic character-based estimate.

**Transport limitation (documented per PRD 15.1):** MockLLM reproduces
application-visible fidelity — status, body bytes, headers, SSE events and
ordering — not TCP packet boundaries or network-level delivery timing.

## Configuration

Configuration is loaded from `configs/config.yaml`, overlaid by
`MOCKLLM_*` environment variables (`__` separates nesting), with `${VAR}`
expansion for secrets:

```bash
MOCKLLM_SERVER__PORT=9090
MOCKLLM_DATABASE__DRIVER=postgres
MOCKLLM_DATABASE__DSN="${DATABASE_URL}"
MOCKLLM_REPLAY__FALLBACK_TO_UPSTREAM=false
```

Key sections: `server`, `database`, `blob_storage`, `recording`,
`replay`, `providers`, `security`, `observability`. See
[configs/config.yaml](configs/config.yaml) — every default is documented
there.

**Hybrid mode:** `replay.fallback_to_upstream` (default `false`) forwards
unmatched requests to the provider instead of mismatching. Every fallback is
explicitly logged and marked with an `X-Mock-Fallback` response header —
replay never silently calls upstream (PRD invariant 11).

## CLI

```bash
mockllm serve [--config path] [--port n]
mockllm version
mockllm health
mockllm record start --name checkout-test [--providers openai,anthropic]
mockllm record list | inspect rec_xxx | stop rec_xxx
mockllm record compile rec_xxx --name my-transcript
mockllm transcript list | inspect tr_xxx | subscribe tr_xxx
mockllm transcript export tr_xxx --output transcript.json
mockllm transcript import transcript.json [--no-preserve-ids]
mockllm replay --transcript tr_xxx [--session sess_xxx]
mockllm session list [--transcript tr_xxx] | reset sess_xxx | close sess_xxx | history sess_xxx
```

All commands accept `--addr` (server base URL) and `--json` (raw JSON
output).

## Storage backends

| Driver | Use |
|---|---|
| `sqlite` (default) | Development and single-node deployments; pure Go, WAL mode |
| `postgres` | Production multi-node deployments (pgx via database/sql) |
| `memory` | Tests and throwaway use (no persistence) |

The schema is dialect-neutral and applied by an embedded migration runner
(`schema_migrations` table; copies also live under `migrations/` for review).
Blob storage is a local filesystem directory by default; the `BlobStore`
interface is the integration point for S3-compatible stores.

Recordings left active by a crash or shutdown are marked `incomplete` at
startup — never silently replayable (PRD 19.4, invariant 15).

## Docker

```bash
make docker          # build the image (multi-stage, non-root, healthcheck)
make up              # compose: mockllm + postgres 17
docker compose up mockllm-sqlite     # sqlite-only variant
```

## Development

```bash
make test        # unit + integration tests
make test-race   # race detector (PRD 28.4)
make vet fmt tidy
make smoke       # end-to-end smoke test of the built binary:
                 #   fake upstream -> record -> compile -> subscribe -> replay
```

Layout (modular monolith):

```text
cmd/mockllm            CLI entrypoint (cobra)
internal/server        router, middleware, health, graceful shutdown
internal/adapters/     openai/ + anthropic/ provider adapters
internal/recording/    lifecycle, capture, streaming capture, persistence queue
internal/transcript/   canonical format, compile, register, import/export
internal/replay/       matcher, executor, streaming replay, sessions
internal/proxy/        transparent upstream proxy with capture
internal/storage/      Store + BlobStore interfaces, SQLite/Postgres/memory
internal/config        koanf-based configuration
internal/observability logging, metrics, tracing hooks
tests/integration      end-to-end: record -> compile -> subscribe -> replay
migrations/            review copies of the embedded SQL migrations
```

## Security notes

- API keys are never persisted: capture replaces redacted header values with
  `[REDACTED]` and supports configurable JSON-path body redaction
  (`security.redact_headers`, `security.redact_json_paths`). Redacted
  transcripts are flagged (`redacted: true`) and never claim full
  request-body fidelity (PRD 21.3).
- Records carry a tenant ID; enforcement against cross-tenant access requires
  an authentication layer (not shipped in V1 — see roadmap).

## Implementation notes & PRD deviations

The PRD's Phase 1-8 scope is implemented. Deliberate deviations, chosen for
build robustness and fewer moving parts:

- **SQL access** is hand-written parameterized SQL instead of sqlc codegen
  (same query semantics; one dialect-neutral schema for SQLite + PostgreSQL
  with `$n` placeholder rebinding).
- **Migrations** use a small embedded runner instead of golang-migrate
  (ordered `.up.sql` files tracked in `schema_migrations`).
- **Metrics** are emitted by a minimal internal registry in Prometheus text
  exposition format instead of pulling client_golang.
- **Tracing** ships as lightweight span hooks (upstream calls, recording
  persistence, compilation, replay) with a no-op default; wiring a full
  OpenTelemetry SDK is a drop-in integration point.
- **PostgreSQL** is fully implemented via pgx (database/sql stdlib mode) and
  covered by the same integration test suite shape; CI should add a
  Testcontainers run against real Postgres.
- OpenAI **Responses API** and **Embeddings** replay work at the generic
  captured-payload level (no deep schema validation of Responses events).

## Definition of done (PRD 35)

A developer can run the server, record OpenAI/Anthropic interactions
(including streaming), compile an immutable transcript, subscribe
independent replay sessions, and replay byte-identical responses offline
with zero upstream calls — with mismatch errors, restart persistence,
credential redaction, and graceful shutdown verified by the test suite
(`go test ./...`, `go test -race ./...`, `scripts/dev-smoke.sh`).

## Contributing

Rules for people and coding agents are in [AGENTS.md](AGENTS.md). Changes are listed in
[CHANGELOG.md](CHANGELOG.md).

## License

MIT — see [LICENSE](LICENSE).
