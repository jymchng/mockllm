# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

New entries go under [Unreleased]. The section for a version is published as
its GitHub release notes.

## [Unreleased]

## [0.1.0] - 2026-12-22

First tagged release.

### Added

- OpenAI- and Anthropic-compatible endpoints with a recording proxy, immutable transcripts and deterministic replay, streaming included.
- SQLite, PostgreSQL and in-memory storage.
- Prebuilt binaries for Linux, macOS and Windows (amd64 and arm64), published for every version tag.

### Changed

- The module path is `github.com/jymchng/mockllm`, so `go install github.com/jymchng/mockllm/cmd/mockllm@latest` works.
- The version comes from the git tag instead of a hard-coded `1.0.0`.

### Fixed

- The Docker image builds with Go 1.26 and includes its default configuration file.
