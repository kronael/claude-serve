# claude-serve

**What it is, in plain English:** a tiny Go program that sits between
your apps and the `claude` command-line tool. Most apps know how to talk
to ChatGPT or to the Anthropic API — they speak two well-known "shapes"
of HTTP. `claude-serve` listens for those same shapes, then *forwards*
the conversation to `claude` on your machine. To the app, it looks like
they're talking to ChatGPT or Anthropic. Really, they're talking to your
local `claude`, which already knows your projects, your files, and the
tools you've set up.

**Why you'd want this:** lots of useful apps — code helpers, chat front
ends, terminal tools — can only talk in those two shapes. `claude-serve`
is the adapter that lets you point any of them at `claude` instead of
the cloud.

**What "streaming" and "steering" mean:** when an answer is long, the
words show up bit by bit as `claude` writes them. That's streaming. If
you close your browser tab in the middle, `claude-serve` tells `claude`
to stop right away instead of finishing the whole essay for nobody —
that's steering.

The same program also speaks **MCP** (Model Context Protocol), which is
a separate way that newer tools talk to AI helpers. That part runs over
a Unix socket so other programs on your computer can plug in.

---

## How to run it

```sh
make build                                    # → tmp/claude-serve
./tmp/claude-serve --http=:11435              # listen for OpenAI + Anthropic HTTP
./tmp/claude-serve --socket=/tmp/cs.sock      # listen for MCP on a unix socket
./tmp/claude-serve                            # MCP on stdio (the default)
./tmp/claude-serve --socket=... --http=:11435 # both at once
```

You need:
- Go ≥ 1.25
- `claude` CLI installed and logged in (tested against 2.1.119)

## Try it

```sh
./tmp/claude-serve --http=:11435 &

# OpenAI-shaped client
curl -s -N http://localhost:11435/v1/chat/completions \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","stream":true,"messages":[{"role":"user","content":"Say hi"}]}'

# Anthropic-shaped client
curl -s -N http://localhost:11435/v1/messages \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","stream":true,"messages":[{"role":"user","content":"Say hi"}]}'
```

Point any tool that accepts an OpenAI base URL (Continue, Cline,
openai-python, hermes, …) or an Anthropic API endpoint at
`http://localhost:11435`.

## Wiring real clients

### `openai` Python SDK

```python
from openai import OpenAI
c = OpenAI(base_url="http://localhost:11435/v1", api_key="not-needed")
print(c.chat.completions.create(
    model="haiku",
    messages=[{"role": "user", "content": "Say hi"}],
).choices[0].message.content)
```

### `anthropic` Python SDK

```python
import anthropic
c = anthropic.Anthropic(base_url="http://localhost:11435", api_key="not-needed")
print(c.messages.create(
    model="haiku", max_tokens=64,
    messages=[{"role": "user", "content": "Say hi"}],
).content[0].text)
```

### pi (sst's CLI coding agent)

Pi reads providers from `~/.pi/agent/models.json`. Add an entry:

```jsonc
{
  "providers": {
    "claude-serve": {
      "baseUrl": "http://localhost:11435/v1",
      "api": "openai-completions",
      "apiKey": "not-needed",
      "models": [
        {"id": "haiku",  "name": "Claude Haiku via claude-serve",  "contextWindow": 200000, "maxTokens": 8000},
        {"id": "sonnet", "name": "Claude Sonnet via claude-serve", "contextWindow": 200000, "maxTokens": 8000}
      ]
    }
  }
}
```

Then:

```sh
pi --provider claude-serve --model haiku -p "your prompt"
```

### hermes (Nous Research's agent)

Hermes accepts an OpenAI-compatible base URL via any of its
provider-specific `*_BASE_URL` env vars. The simplest route:

```sh
export OPENAI_API_KEY=not-needed
export OPENAI_BASE_URL=http://localhost:11435/v1
hermes model set openai:haiku   # or use /model from inside hermes
hermes -p "your prompt"
```

For other tools (Continue, Cline, aider, etc.), the pattern is the
same: set the OpenAI base URL to `http://localhost:11435/v1`, the API
key to any non-empty string, and pick `haiku` / `sonnet` / `opus` as
the model.

## Conversations that remember (multi-turn)

By default, every HTTP call is a fresh, forgetful session. To keep
talking to the same `claude` and reuse its memory + prompt cache, pass
an `X-Session-Id` header. The first response echoes it back; reuse it
on the next call.

```sh
# Turn 1 — capture the session id.
RESP=$(curl -sD - http://localhost:11435/v1/chat/completions \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","messages":[{"role":"user","content":"My favorite color is blue."}]}')
SID=$(echo "$RESP" | grep -i '^x-session-id:' | awk '{print $2}' | tr -d '\r')

# Turn 2 — same session; claude remembers.
curl -s http://localhost:11435/v1/chat/completions \
  -H 'content-type: application/json' \
  -H "X-Session-Id: $SID" \
  -d '{"model":"haiku","messages":[{"role":"user","content":"What color did I say?"}]}'

# Manage sessions explicitly.
curl http://localhost:11435/v1/sessions
curl -X DELETE http://localhost:11435/v1/sessions/$SID
```

When `X-Session-Id` exists, the server sends only the latest user
message — claude already has the prior context. When it doesn't, the
server creates the session with that ID and seeds it with the full
history. Sessions auto-close after `--idle-timeout` (default 30 min).

## HTTP endpoints

| Path | Method | Purpose |
|---|---|---|
| `/health` | GET | liveness |
| `/v1/models` | GET | model list (sonnet, opus, haiku) |
| `/v1/chat/completions` | POST | OpenAI chat — streaming + non-streaming |
| `/v1/messages` | POST | Anthropic Messages — streaming + non-streaming |
| `/v1/sessions` | GET | list active sessions |
| `/v1/sessions/{id}` | GET | session metadata |
| `/v1/sessions/{id}` | DELETE | terminate one session |

## MCP tools

When you run with `--socket=PATH`, other programs on the same machine
can talk to claude-serve as an MCP server:

| Tool | Description |
|---|---|
| `session.create` | spawn a claude subprocess; returns `session_id` |
| `session.list` | list active sessions |
| `session.close` | terminate a session |
| `session.send` | send user message; streams reply via `notifications/progress` |
| `session.interrupt` | interrupt the in-flight turn |
| `session.set_model` | change model on an active session |
| `session.set_permission_mode` | change permission mode |

MCP `notifications/cancelled` from the client triggers the same
mid-stream interrupt the HTTP disconnect does.

## Tests

```sh
make test    # fast unit tests, no real CLI
make smoke   # 16 real-claude integration tests, ~$0.10/run, under -race
```

The smoke suite covers driver behavior, the session manager, both HTTP
APIs (streaming + non-streaming + multi-turn), mid-stream steering on
HTTP disconnect, MCP cancellation triggering interrupt, concurrent
same-session serialization, and idle-sweep correctness.

## How it works under the hood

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
                                │  multi-turn, sendMu,    │
                                │  in-flight counter,     │
                                │  orphaned-result count  │
                                └────────────┬────────────┘
                                             │ stdin/stdout NDJSON
                                             ▼
                                ┌─────────────────────────┐
                                │  claude subprocess      │
                                │  --input-format         │
                                │  stream-json …          │
                                └─────────────────────────┘
```

Steering wiring: every surface (HTTP streaming, HTTP non-streaming, MCP
`session.send`) installs an `internal/steer.Steerer`. When the caller's
context fires (browser closed, MCP-client cancelled, …), the steerer
sends a `control_request{interrupt}` on the claude session. That's the
exact same wire-level interrupt the Anthropic Agent SDK and the VS Code
chat panel use.

## Layout

```
cmd/claude-serve/    CLI entrypoint
internal/claude/     NDJSON driver — subprocess, events, control_request
internal/session/    session manager — lifecycle, in-flight counter
internal/mcp/        MCP server (mark3labs/mcp-go) + unix transport
internal/httpapi/    HTTP server — OpenAI + Anthropic shapes over SSE
internal/steer/      shared disconnect → Interrupt watcher
test/smoke/          real-`claude` integration tests
```

## Limits

- One `claude` subprocess per session. With multi-turn (`X-Session-Id`),
  cache + conversation state are reused; without it, each request pays a
  cold-start cost (~1s).
- Single-user, local. No auth, no rate limits — the server is meant to
  be reached over loopback or a unix socket.
- The `temperature`, `top_p`, `n`, `logprobs`, `tools`, `response_format`
  fields are accepted but currently ignored. The model itself handles
  those defaults; if you need them honored, file an issue or PR.

## License

GPL-3.0. See [LICENSE](LICENSE).
