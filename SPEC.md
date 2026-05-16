# claude-serve — spec

**What it does in one sentence:** runs the local `claude` CLI as a
server so other apps can talk to it through familiar protocols (OpenAI
HTTP, Anthropic HTTP, MCP).

## Status — v2.0.0

| Component | Status |
|---|---|
| Go NDJSON driver (`internal/claude`) | shipped |
| Session manager (`internal/session`) | shipped |
| MCP server (`internal/mcp`) | shipped — stdio + unix socket |
| HTTP API (`internal/httpapi`) | shipped — OpenAI + Anthropic + sessions |
| Disconnect-triggered interrupt (`internal/steer`) | shipped — covers HTTP streaming, HTTP non-streaming, MCP |
| Real-`claude` smoke suite | shipped — 16 tests under `-race`, ~$0.10/run |

## Architecture

```
                 HTTP (OpenAI or Anthropic shape)       MCP (stdio or unix)
                              │                                │
                              ▼                                ▼
                ┌──────────────────────────┐        ┌────────────────────┐
                │  internal/httpapi        │        │  internal/mcp      │
                └────────────┬─────────────┘        └──────────┬─────────┘
                             │                                 │
                             └───────────────┬─────────────────┘
                                             ▼
                                ┌─────────────────────────┐
                                │  internal/session       │
                                └────────────┬────────────┘
                                             │ stdin/stdout NDJSON
                                             ▼
                                ┌─────────────────────────┐
                                │  claude subprocess      │
                                └─────────────────────────┘
```

Spawn argv:

```
claude --input-format stream-json --output-format stream-json --verbose \
       --model <sonnet|opus|haiku>
```

No `-p`. Same wire shape the Anthropic Agent SDK and the VS Code chat
panel use.

## Session model

- One `claude` subprocess per session.
- Sessions live in `internal/session.Manager`, keyed by stable UUIDs.
- HTTP callers select a session via the `X-Session-Id` header; absent
  means stateless one-shot.
- `sendMu` serializes concurrent same-session writes (claude processes
  one turn at a time).
- Idle sweep closes sessions with no `Send` activity for
  `--idle-timeout` (default 30 min); in-flight Sends are skipped.

## Steering (mid-turn interrupt)

When a caller goes away mid-turn, `internal/steer.Steerer` fires
exactly one `control_request{subtype:"interrupt"}` on the underlying
session. Wired into all three surfaces:

- HTTP streaming handlers: client closes SSE → request ctx fires →
  interrupt.
- HTTP non-streaming handlers: same.
- MCP `session.send`: client sends `notifications/cancelled` → ctx
  fires → interrupt.

The session counts the interrupted turn (via the dispatch goroutine's
`orphanedResults` counter) so accounting stays honest.

## Limits (by design)

- Single-user, local-host. No auth, no rate limits, no body-size limit
  on the HTTP server. Bind to loopback or a unix socket only.
- Multi-turn over HTTP relies on the client cooperating: when a session
  exists, only the latest user message is sent — claude already has
  the prior context. If the client edits earlier history out of band,
  claude's view is the authoritative one. This is documented; not a
  bug.
- Sampling parameters (`temperature`, `top_p`, `n`, `logprobs`,
  `tools`, `response_format`) are accepted but currently ignored.

## Layout

```
cmd/claude-serve/    CLI entrypoint
internal/claude/     NDJSON driver
internal/session/    session manager — lifecycle, in-flight counter,
                     orphaned-result counter
internal/mcp/        MCP server + unix transport
internal/httpapi/    HTTP server — OpenAI + Anthropic shapes over SSE
internal/steer/      shared disconnect → Interrupt watcher
test/smoke/          real-`claude` integration suite (16 tests)
```

## Tests

```
make test    # fast unit tests
make smoke   # 16 real-claude integration tests under -race
```

## Related work

This codebase is a sibling of the ant runtime designed for arizuko —
see [arizuko/specs/10/c-ant-mcp-runtime.md](../arizuko/specs/10/c-ant-mcp-runtime.md)
for the broader system the same approach plugs into. The packages
here may eventually migrate into `arizuko/ant/`; until then,
`claude-serve` ships as a standalone tool.
