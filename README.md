# claude-serve

Local HTTP adapter for the `claude` CLI. Exposes OpenAI Chat Completions
and Anthropic Messages APIs backed by a local `claude` subprocess.

## Quick start

Requirements: `claude` CLI installed and logged in, Go ≥ 1.22.

```sh
git clone https://github.com/onvos/claude-serve
cd claude-serve
make build
./tmp/claude-serve --http=127.0.0.1:11435
```

Network exposure (requires auth):

```sh
./tmp/claude-serve --http=0.0.0.0:11435 --api-key=your-token
```

## Client settings

**OpenAI-compatible clients** (Continue, Cline, aider, openai-python, …):

| Setting | Value |
|---|---|
| Base URL | `http://127.0.0.1:11435/v1` |
| API key | any non-empty string (or your real token if `--api-key` is set) |

**Anthropic-compatible clients** (anthropic-python, …):

| Setting | Value |
|---|---|
| Base URL | `http://127.0.0.1:11435` |
| API key | any non-empty string (or your real token if `--api-key` is set) |

**Models:** `haiku`, `sonnet`, `opus`. Versioned Claude model IDs
(`claude-3-5-sonnet-20241022`, `claude-sonnet-4-5`, …) are normalized
to the matching family. Unknown names fall back to `sonnet`.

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

## Flags

| Flag | Default | Description |
|---|---|---|
| `--http` | — | HTTP listen address, e.g. `127.0.0.1:11435` |
| `--socket` | — | Unix socket path for MCP server |
| `--api-key` | — | Require `Authorization: Bearer <key>` on all endpoints except `/health` |
| `--idle-timeout` | `30m` | Close sessions idle for at least this long |
| `-v` | false | Verbose request logging |

## Security

No auth by default — safe for loopback only. If binding to a non-loopback
address, set `--api-key`. `/health` is always unauthenticated. Everything
else returns `401` when a key is configured and the `Authorization: Bearer
<key>` header is absent or wrong. Auth scheme matching is case-insensitive
(`Bearer` / `bearer` both work); the token is case-sensitive.

## Sessions and caching

- Clients that re-send the full conversation history each turn are
  automatically routed to the same `claude` subprocess — no configuration
  needed. This keeps the prompt cache active across turns.
- Pin a session explicitly with `X-Session-Id: <uuid>`. Takes precedence
  over auto-routing.
- Sessions close after `--idle-timeout` of inactivity.
- Disconnecting mid-stream sends an interrupt to the underlying session;
  the in-flight turn ends immediately instead of running to completion.

Inspect sessions:

```sh
curl http://127.0.0.1:11435/v1/sessions          # list with usage
curl http://127.0.0.1:11435/v1/sessions/$SID      # one session
curl -X DELETE http://127.0.0.1:11435/v1/sessions/$SID
```

## API surface

| Endpoint | Notes |
|---|---|
| `GET /health` | Liveness — always 200, no auth required |
| `GET /v1/models` | Model list (`haiku`, `sonnet`, `opus`) |
| `POST /v1/chat/completions` | OpenAI shape, streaming + non-streaming |
| `POST /v1/messages` | Anthropic shape, streaming + non-streaming |
| `GET /v1/sessions` | All sessions with per-session usage |
| `GET /v1/sessions/{id}` | One session: turns, tokens, cost |
| `DELETE /v1/sessions/{id}` | Terminate a session |
| `GET /metrics` | Prometheus exposition |

## Limitations

- Single-user, local. No rate limiting, no body-size limit.
- `temperature`, `top_p`, `n`, `tools`, `response_format` and other
  sampling fields are accepted but currently ignored; claude's defaults apply.
- Not a hosted multi-tenant gateway.

## MCP

Run as an MCP server (stdio or unix socket) instead of HTTP:

```sh
./tmp/claude-serve                        # MCP on stdio (default)
./tmp/claude-serve --socket=/tmp/cs.sock  # MCP on unix socket
./tmp/claude-serve --http=:11435 --socket=/tmp/cs.sock  # both
```

MCP tools: `session.create`, `session.list`, `session.close`,
`session.send`, `session.interrupt`, `session.set_model`,
`session.set_permission_mode`.

## Integrations

<details>
<summary>openai Python SDK</summary>

```python
from openai import OpenAI
client = OpenAI(base_url="http://127.0.0.1:11435/v1", api_key="x")
```

Or set `OPENAI_BASE_URL=http://127.0.0.1:11435/v1` and any tool using
the SDK will use claude-serve automatically.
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

## Docs

- [ARCHITECTURE.md](ARCHITECTURE.md) — internals
- [CHANGELOG.md](CHANGELOG.md) — version history

## License

GPL-3.0. See [LICENSE](LICENSE).
