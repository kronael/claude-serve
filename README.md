# claude-serve

Pure-Go adapter that fronts the local `claude` CLI with three usable surfaces:

- **MCP** server (stdio or unix socket) — for IDE clients, the Anthropic Agent
  ecosystem, and orchestrators that speak MCP.
- **OpenAI-compatible HTTP API** — `POST /v1/chat/completions`, streaming +
  non-streaming. Drop-in for tools that take a configurable OpenAI base URL.
- **Anthropic Messages API** — `POST /v1/messages`, streaming + non-streaming.
  Drop-in for tools that speak the Messages API natively.

All three are backed by the same session manager that drives `claude` via its
bidirectional NDJSON protocol (`--input-format stream-json --output-format
stream-json --verbose`, no `-p`).

**Steering**: mid-stream client disconnect (close the SSE connection) triggers
`Driver.Interrupt` on the underlying claude session. Same wire-level interrupt
the SDK and IDE chat panel use.

## Requirements

- Go ≥ 1.25
- `claude` CLI on PATH, logged in (tested against 2.1.119)

## Build & run

```sh
make build                                    # → tmp/claude-serve
./tmp/claude-serve                            # MCP on stdio (default)
./tmp/claude-serve --socket=/tmp/cs.sock      # MCP on unix socket
./tmp/claude-serve --http=:11435              # OpenAI + Anthropic HTTP
./tmp/claude-serve --socket=... --http=:11435 # all three at once
```

## Try it

```sh
./tmp/claude-serve --http=:11435 &

# OpenAI shape
curl -s -N http://localhost:11435/v1/chat/completions \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","stream":true,"messages":[{"role":"user","content":"Say hi"}]}'

# Anthropic shape
curl -s -N http://localhost:11435/v1/messages \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","stream":true,"messages":[{"role":"user","content":"Say hi"}]}'
```

Point any tool that accepts an OpenAI base URL (Continue, Cline, openai-python,
…) or an Anthropic API endpoint at `http://localhost:11435`.

## Multi-turn

For real multi-turn (claude's session state and prompt cache reused), pass an
`X-Session-Id` header. The server echoes it back so clients can capture it from
the first response:

```sh
# Turn 1 — capture the X-Session-Id header.
RESP=$(curl -sD - http://localhost:11435/v1/chat/completions \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","messages":[{"role":"user","content":"My favorite color is blue."}]}')
SID=$(echo "$RESP" | grep -i '^x-session-id:' | awk '{print $2}' | tr -d '\r')

# Turn 2 — same session; claude remembers the prior turn.
curl -s http://localhost:11435/v1/chat/completions \
  -H 'content-type: application/json' \
  -H "X-Session-Id: $SID" \
  -d '{"model":"haiku","messages":[{"role":"user","content":"What color did I say?"}]}'

# List / delete the session explicitly.
curl http://localhost:11435/v1/sessions
curl -X DELETE http://localhost:11435/v1/sessions/$SID
```

When `X-Session-Id` is supplied and the session exists, the server sends only
the latest user message to claude (prior context is assumed to live in the
session). When the session doesn't exist, the server creates it with that ID
and seeds it with the full message history. When no header is supplied, every
request is a fresh ephemeral session.

Sessions auto-close after `--idle-timeout` (default 30 min) with no activity.

## MCP tools exposed

| Tool | Description |
|---|---|
| `session.create` | spawn a claude subprocess; returns `session_id` |
| `session.list` | list active sessions |
| `session.close` | terminate a session |
| `session.send` | send user message; streams reply via `notifications/progress` |
| `session.interrupt` | interrupt the in-flight turn |
| `session.set_model` | change model on an active session |
| `session.set_permission_mode` | change permission mode |

## Tests

```sh
make test    # unit tests (<5s, no real CLI)
make smoke   # 10 real-claude integration tests, costs ~$0.10/run
```

Smoke set covers: driver basic turn, session streaming, mid-stream interrupt,
HTTP health, HTTP models, OpenAI non-streaming, OpenAI streaming, Anthropic
non-streaming, Anthropic streaming, OpenAI steering (disconnect → interrupt).

## Layout

```
cmd/claude-serve/  CLI entrypoint
internal/claude/   NDJSON driver — subprocess, events, control_request
internal/session/  session manager — lifecycle, streaming sink
internal/mcp/      MCP server (mark3labs/mcp-go) + unix transport
internal/httpapi/  HTTP server — OpenAI + Anthropic shapes over SSE
test/smoke/        real-`claude` integration tests
```

## Endpoints

| Path | Method | Purpose |
|---|---|---|
| `/health` | GET | liveness |
| `/v1/models` | GET | OpenAI/Anthropic-shaped model list |
| `/v1/chat/completions` | POST | OpenAI chat (streaming + non-streaming) |
| `/v1/messages` | POST | Anthropic Messages (streaming + non-streaming) |
| `/v1/sessions` | GET | list active sessions |
| `/v1/sessions/{id}` | GET | session metadata |
| `/v1/sessions/{id}` | DELETE | terminate one session |

## Limits

- One claude subprocess per session. With multi-turn (via `X-Session-Id`),
  cache and conversation state are reused across HTTP calls.
- Stateless mode (no session header): each request flattens message history
  into a transcript-style prompt and spawns a fresh session. Simple and
  correct, but no cache reuse and a cold-start cost per call (~1s).
