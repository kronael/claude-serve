# Changelog

All notable changes to this project. Format based on
[Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/); this
project adheres to [semantic versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [2.0.1] - 2026-05-16

> Pi (sst's CLI coding agent) now round-trips end-to-end. Two bug
> fixes surfaced by trying real clients: `Content` array shape in
> OpenAI requests is accepted, and HTTP-only mode no longer exits
> immediately on startup.

### Added

- `TestPiAgentRoundTrip` — real `pi` invocation against `claude-serve`,
  registers a `claude-serve` provider in pi's `models.json`, asserts
  the round-trip prints the expected marker.
- README: concrete config snippets for the OpenAI / Anthropic Python
  SDKs, pi, and hermes.

### Fixed

- OpenAI `messages[i].content` accepts both `string` and the modern
  `[{"type":"text","text":"…"}]` array shape (pi and recent OpenAI SDKs
  send the array form).
- HTTP-only mode (`--http=:PORT` without `--socket`) no longer exits
  immediately because `startMCP` was sending nil to its done channel.

## [2.0.0] - 2026-05-16

> Full rewrite. claude-serve is now a pure-Go adapter that fronts the
> local `claude` CLI over its bidirectional NDJSON protocol — no `-p`,
> no SDK. One process, three surfaces (MCP / OpenAI / Anthropic) with
> mid-stream interrupt on caller disconnect.

### Breaking

- Rewritten from scratch. The previous Go HTTP server (auth.go,
  server.go, websocket.go, examples/*, openapi.go) and its config
  shape are gone. There is no upgrade path; this is a new product
  under the same name.
- WebSocket transport removed.
- JWT auth and the auth subcommand removed. Single-user, local-host
  scope only — bind to loopback or a unix socket.

### Added

- MCP server on stdio or unix socket. Tools: `session.create`,
  `session.list`, `session.close`, `session.send`, `session.interrupt`,
  `session.set_model`, `session.set_permission_mode`. Streaming via
  `notifications/progress`.
- OpenAI Chat Completions API at `POST /v1/chat/completions` —
  streaming + non-streaming.
- Anthropic Messages API at `POST /v1/messages` — streaming +
  non-streaming.
- Multi-turn via `X-Session-Id` header. Claude's conversation state
  and prompt cache are reused across HTTP calls. The server echoes
  the header back so clients can capture it from turn 1.
- Mid-turn interrupt on caller disconnect. Wired into HTTP streaming,
  HTTP non-streaming, and MCP `notifications/cancelled` paths via
  one `internal/steer` helper.
- Session management: `GET /v1/sessions`, `GET /v1/sessions/{id}`,
  `DELETE /v1/sessions/{id}`. Idle sweep auto-closes unused sessions
  after `--idle-timeout` (default 30 min).
- 16 real-claude smoke tests under `-race` (`make smoke`, ~75s).

### Changed

- Driver no longer binds the claude subprocess to the caller's
  context — sessions outlive any single HTTP request.

## [1.0.0]

Prior shape — multi-API Go HTTP server with Ollama / OpenAI / WebSocket
endpoints and JWT auth. Tagged retroactively for history. See `git show
v1.0.0` for the tree at that point.

[Unreleased]: https://github.com/onvos/claude-serve/compare/v2.0.1...HEAD
[2.0.1]: https://github.com/onvos/claude-serve/compare/v2.0.0...v2.0.1
[2.0.0]: https://github.com/onvos/claude-serve/compare/v1.0.0...v2.0.0
[1.0.0]: https://github.com/onvos/claude-serve/releases/tag/v1.0.0
