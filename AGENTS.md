# AGENTS.md

Instructions for any autonomous agent (Claude Code, Codex, or a human in a
hurry) working in this repository.

## What this project is

MockLLM is an OpenAI- and Anthropic-compatible mock server written in Go. It
records real provider traffic, compiles it into immutable transcripts, and
replays the exact responses, streaming included, without contacting the
provider.

Before changing anything, read:

1. `README.md`: architecture, matching modes, configuration, known deviations.
2. `api/openapi.yaml`: the HTTP surface.
3. `configs/config.yaml`: every setting and its default.

## Ground rules

* **Replay never silently calls upstream.** A request that does not match
  returns `REPLAY_MISMATCH`. The only exception is
  `replay.fallback_to_upstream`, which is off by default, logged, and marked
  with `X-Mock-Fallback`.
* **Replay is deterministic.** The same transcript, session and request give
  the same bytes and the same SSE event order. Raw recorded bytes are
  authoritative; never re-encode a body on the replay path.
* **Transcripts are immutable.** They are content-hashed at compile time.
  Compile a new one instead of editing one.
* **Credentials are never persisted.** Everything that writes captured data
  goes through `internal/redact`. A new header or field that can carry a secret
  is redacted by default and has a test.
* **Recording must not alter traffic.** The application sees what the provider
  sent, even when capture fails.
* **Advance cursors with compare-and-swap.** Sessions are independent and
  requests may be concurrent. Do not read then write a cursor.
* **Every storage backend behaves the same.** A `Store` change covers SQLite,
  PostgreSQL and memory. SQL migrations are append-only, and the copies in
  `migrations/` and `internal/storage/sqlstore/migrations/` stay identical.
* **No hidden global state.** Dependencies (store, blobs, config, logger) are
  injected through constructors. Tests must be able to run two independent
  servers in one process.
* **The version comes from the git tag.** Never write a version number in Go
  code. `cmd/mockllm/version.go` is the single place that resolves it.
* **No personal information.** This repository is public. Do not commit names,
  emails, local paths, hostnames, keys or real provider transcripts. Summarise
  instructions and questions in the logs below rather than pasting anything
  private.
* **Keep `REQUIREMENTS.md` and `PROGRESS.md` current.** Log every instruction
  the project owner gives in `REQUIREMENTS.md`, with its status (✅ / 🚧 / ⏳), as
  soon as it is given. Record what was done, its evidence and what is still
  open in `PROGRESS.md` whenever a piece of work is finished or its state
  changes. Both are committed with the work.
* **Record every question and answer in `ANSWERS.md`.** When the project owner
  asks a question, append it with the date, the question and the answer given
  (with the files or evidence it rests on), as soon as it is answered. Commit
  it with the next piece of work.
* **Note every how-to answer in a guide as well.** An answer that tells a user
  how to do something, or how MockLLM behaves, also goes into `README.md` or a
  topic guide under `docs/guides/`. `ANSWERS.md` is the dated record; the guide
  is what users read, so update it when a fix changes the answer.

## Conventions

* Go 1.26, standard project layout, `internal/` for everything not public.
* Errors: wrap with `%w`. Sentinel errors live beside the interface they belong
  to (`storage.ErrNotFound`). API errors go through `internal/apierrors`.
* Contexts: accept `context.Context` first; never store it in a struct.
* JSON field names: `snake_case`. IDs come from `internal/ids` and are prefixed
  (`rec_`, `int_`, `sev_`, `tr_`, `sess_`, `rex_`, `req_`).
* Tests: table-driven where natural, `t.Parallel()` where safe. No test may
  require network access or a real API key; use the fake upstream in
  `tests/integration/upstream.go`.
* Timestamps: UTC, through `storage.NowUTC()`. Never store local time.
* One package per concern; avoid `util`/`common` grab-bags.

## Commands

```sh
make build      # ./bin/mockllm
make test       # go test ./...
make test-race  # go test -race ./...
make vet fmt    # go vet, gofmt
make smoke      # end-to-end: record, compile, subscribe, replay
make run        # server on :8080 with SQLite
make docker     # build the image
```

## Definition of done

A change is done when:

1. `gofmt -l .` prints nothing, and `go build ./...` and `go vet ./...` are clean.
2. `go test -race ./...` passes, and new behaviour has tests.
3. `make smoke` passes if recording, transcripts or replay changed.
4. Public HTTP changes are reflected in `api/openapi.yaml`.
5. New settings are in `configs/config.yaml`, with their default documented.
6. No new dependency without a strong reason; prefer the standard library.
7. `CHANGELOG.md` has an entry under *Unreleased*.

## Releasing

1. Move the *Unreleased* entries in `CHANGELOG.md` into a `## [X.Y.Z] - date`
   section and commit it to `main`.
2. Wait for CI to pass on that commit.
3. `git tag vX.Y.Z && git push origin vX.Y.Z`

`.github/workflows/release.yml` tests the tag, builds the binaries and publishes
them with that changelog section as the notes. Never move or reuse a published
tag: the Go module proxy keeps the first version it saw.

## Where things live

| Concern | File(s) |
| --- | --- |
| CLI and version | `cmd/mockllm/` |
| Wiring | `internal/app/app.go` |
| Routes, middleware, health | `internal/server/` |
| Provider adapters | `internal/adapters/openai/`, `internal/adapters/anthropic/` |
| Recording proxy | `internal/proxy/` |
| Capture, queue, compile | `internal/recording/` |
| Transcript format, import/export | `internal/transcript/` |
| Matching, sessions, replay | `internal/replay/`, `internal/matchutil/` |
| SSE parsing | `internal/sse/` |
| Redaction | `internal/redact/` |
| Persistence | `internal/storage/` |
| Configuration | `internal/config/` |
| End-to-end tests | `tests/integration/`, `scripts/dev-smoke.sh` |

## Anti-patterns seen in this space

* Making a mismatch "helpful" by guessing the closest response. A wrong replay
  is worse than a clear error.
* Comparing requests on volatile fields (timestamps, request IDs, credentials).
* Buffering a stream while recording, which changes what the application sees.
* Loosening the default matching mode to make one test pass. Use a
  per-request `X-Mock-Match-Mode` or the ignore lists.
