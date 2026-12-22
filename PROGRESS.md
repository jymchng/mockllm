# Progress

What was done, the evidence, and what is still open. Newest first. Rule: see
`AGENTS.md`.

## Dynamic version, agent rules and v0.1.0 (R6, R7, R8), 2026-12-22

- `cmd/mockllm/version.go` resolves the version from the linker flag, then Go build info, then `dev`. Covered by `version_test.go`.
- The Docker image takes a `VERSION` build argument; `make docker` passes `git describe`.
- Releases use the matching `CHANGELOG.md` section as their notes.
- Added `AGENTS.md`, `CLAUDE.md` and the logs it requires.
- Open: CI starts the container on PostgreSQL, but the Go test suite does not run against it.
