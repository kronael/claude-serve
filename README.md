# claude-serve

Turns local `claude` into an OpenAI- or Anthropic-compatible HTTP API.
Point any existing AI tool at it; it talks to your already-running `claude`
subscription instead of the cloud.

> *Most of the weird things in software arise because of twisted price signals.*
> — paraphrasing Charlie Munger
>
> You pay a flat rate for a Claude subscription. Every existing AI tool
> charges you again per token via the API. claude-serve routes around that.

Bonus: you get full `claude` capabilities — MCP servers, file access,
project context, tools — not the stripped-down Messages API surface.
Sessions are kept alive across turns so the prompt cache actually works.
Closing a stream mid-response interrupts the subprocess immediately.

---

## Quick start

Verify `claude` is ready first:

```sh
claude --version
claude -p "ping"    # should return something, not hang
```

Then build and run:

```sh
git clone https://github.com/onvos/claude-serve
cd claude-serve
make build
./tmp/claude-serve --http=127.0.0.1:11435
```

Smoke test it:

```sh
curl http://127.0.0.1:11435/health
# → {"status":"ok"}
```

Network exposure (use `--api-key` any time you bind beyond loopback):

```sh
./tmp/claude-serve --http=0.0.0.0:11435 --api-key=your-token
```

---

## Client settings

**OpenAI-compatible** (Continue, Cline, aider, openai-python, …):

| Setting | Value |
|---|---|
| Base URL | `http://127.0.0.1:11435/v1` |
| API key | any non-empty string (or your bearer token if `--api-key` is set) |

**Anthropic-compatible** (anthropic-python, …):

| Setting | Value |
|---|---|
| Base URL | `http://127.0.0.1:11435` |
| API key | any non-empty string (or your bearer token if `--api-key` is set) |

**Models:** `haiku`, `sonnet`, `opus`. Any versioned Claude model ID
(`claude-3-5-sonnet-20241022`, `claude-sonnet-4-5`, …) is normalized to the
matching family. Unknown names silently fall back to `sonnet` — if routing
matters, use the bare names.

---

## Example

```sh
# OpenAI shape
curl http://127.0.0.1:11435/v1/chat/completions \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","messages":[{"role":"user","content":"ping"}]}'

# Anthropic shape
curl http://127.0.0.1:11435/v1/messages \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","messages":[{"role":"user","content":"ping"}]}'
```

Add `"stream": true` to either for SSE streaming.

---

## Flags

| Flag | Default | Description |
|---|---|---|
| `--http` | — | HTTP listen address, e.g. `127.0.0.1:11435` |
| `--socket` | — | Unix socket path for MCP server |
| `--api-key` | — | Require `Authorization: Bearer <key>` on all endpoints except `/health` |
| `--idle-timeout` | `30m` | Close sessions idle for at least this long |
| `-v` | false | Verbose request logging |

---

## Security

No auth by default — safe for loopback only. With `--api-key` set,
everything except `/health` requires `Authorization: Bearer <key>`.
The scheme is case-insensitive (`Bearer` / `bearer` both work); the
token is not.

---

## Sessions and caching

Clients that re-send the full conversation history each turn are
automatically routed to the same `claude` subprocess — no configuration
needed. This is why prompt caching actually works: same subprocess,
same context window, claude's cache hit rate stays high.

- Pin a session with `X-Session-Id: <uuid>` — takes precedence over auto-routing
- Sessions close after `--idle-timeout` of inactivity (default 30m)
- Closing a stream mid-response interrupts the subprocess immediately —
  tokens stop, you don't pay for the rest of the generation

```sh
curl http://127.0.0.1:11435/v1/sessions          # list with usage + cost
curl http://127.0.0.1:11435/v1/sessions/$SID      # one session
curl -X DELETE http://127.0.0.1:11435/v1/sessions/$SID
```

---

## API surface

| Endpoint | Notes |
|---|---|
| `GET /health` | Always 200, no auth required |
| `GET /v1/models` | Model list (`haiku`, `sonnet`, `opus`) |
| `POST /v1/chat/completions` | OpenAI shape, streaming + non-streaming |
| `POST /v1/messages` | Anthropic shape, streaming + non-streaming |
| `GET /v1/sessions` | All sessions with per-session token usage and cost |
| `GET /v1/sessions/{id}` | One session: turns, tokens, cost |
| `DELETE /v1/sessions/{id}` | Terminate a session |
| `GET /metrics` | Prometheus exposition |

---

## Limitations

- Single-user, local. No rate limiting, no body-size limit, no auth on
  the subprocess itself — if `claude` needs re-login it will hang.
- `temperature`, `top_p`, `n`, `tools`, `response_format` and other
  sampling fields are accepted but ignored; claude's defaults apply.
- Not a hosted multi-tenant gateway.

---

## MCP

Run as an MCP server instead of (or alongside) HTTP:

```sh
./tmp/claude-serve --socket=/tmp/cs.sock          # MCP on unix socket
./tmp/claude-serve --http=:11435 --socket=/tmp/cs.sock  # both
```

Tools: `session.create`, `session.list`, `session.close`, `session.send`
(streaming via `notifications/progress`), `session.interrupt`,
`session.set_model`, `session.set_permission_mode`.

Claude Desktop `mcpServers` entry:

```json
{
  "claude-serve": {
    "command": "/path/to/claude-serve",
    "args": ["--socket=/tmp/cs.sock"]
  }
}
```

---

## Integrations

<details>
<summary>openai Python SDK</summary>

```python
from openai import OpenAI
client = OpenAI(base_url="http://127.0.0.1:11435/v1", api_key="x")
```

Or just set `OPENAI_BASE_URL=http://127.0.0.1:11435/v1` — any tool
using the SDK picks it up automatically.
</details>

<details>
<summary>anthropic Python SDK</summary>

```python
import anthropic
client = anthropic.Anthropic(base_url="http://127.0.0.1:11435", api_key="x")
```
</details>

<details>
<summary>pi (sst)</summary>

Add to `~/.pi/agent/models.json`:

```json
{
  "providers": {
    "claude-serve": {
      "baseUrl": "http://127.0.0.1:11435/v1",
      "api": "openai-completions",
      "apiKey": "x",
      "models": [
        {"id": "haiku",  "name": "Haiku",  "contextWindow": 200000, "maxTokens": 8000},
        {"id": "sonnet", "name": "Sonnet", "contextWindow": 200000, "maxTokens": 8000}
      ]
    }
  }
}
```
</details>

<details>
<summary>hermes (Nous Research)</summary>

```sh
export OPENROUTER_BASE_URL=http://127.0.0.1:11435/v1
export OPENROUTER_API_KEY=x
hermes chat --provider openrouter -m haiku -q "your prompt"
```
</details>

---

## Docs

- [ARCHITECTURE.md](ARCHITECTURE.md) — internals
- [CHANGELOG.md](CHANGELOG.md) — version history

## License

GPL-3.0. See [LICENSE](LICENSE).
