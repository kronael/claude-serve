# claude-serve

HTTP server exposing [Claude Code CLI](https://docs.anthropic.com/en/docs/claude-code)
via Ollama and OpenAI compatible APIs.

**Use case**: Run Claude Code as a local API for IDE integrations, scripts,
or tools expecting Ollama/OpenAI endpoints.

## Requirements

- Go 1.23+
- [Claude Code CLI](https://docs.anthropic.com/en/docs/claude-code) installed and authenticated

## Quick Start

```sh
make build
./tmp/main
```

Server runs at http://localhost:11435

Test:
```sh
curl -X POST http://localhost:11435/api/chat \
  -d '{"model":"claude-code","messages":[{"role":"user","content":"hello"}]}'
```

## Configuration

Environment variables or `.env` file:

| Variable | Default | Description |
|----------|---------|-------------|
| `ADDRESS` | `127.0.0.1:11435` | Server bind address |
| `CLAUDE_PATH` | `claude` | Path to Claude CLI |
| `CLAUDE_TIMEOUT` | `5m` | Request timeout |
| `CLAUDE_WORKING_DIR` | `/tmp` | Temp directory |
| `JWT_SECRET` | (empty) | JWT secret (empty = no auth) |

## Authentication

```sh
./examples/auth
# Output:
# JWT_SECRET=<secret>           # Add to .env, restart server
# export JWT_TOKEN=<token>      # Use in requests
```

## API

### Ollama (`/api/*`)

```sh
curl http://localhost:11435/api/tags
curl -X POST http://localhost:11435/api/chat \
  -d '{"model":"claude-code","messages":[{"role":"user","content":"hello"}]}'
curl -X POST http://localhost:11435/api/generate \
  -d '{"model":"claude-code","prompt":"hello"}'
```

Response (streaming NDJSON):
```json
{"model":"claude-code","message":{"role":"assistant","content":"Hi"},"done":false}
{"model":"claude-code","message":{"role":"assistant","content":""},"done":true}
```

### OpenAI (`/v1/*`)

```sh
curl http://localhost:11435/v1/models
curl -X POST http://localhost:11435/v1/chat/completions \
  -d '{"model":"claude-code","messages":[{"role":"user","content":"hello"}]}'
```

Response (streaming SSE):
```
data: {"id":"...","choices":[{"delta":{"content":"Hi"}}]}
data: [DONE]
```

### WebSocket

```sh
curl http://localhost:11435/v1/sessions                    # List sessions
websocat ws://localhost:11435/v1/claude-stream             # Interactive
websocat 'ws://localhost:11435/v1/claude-stream?session=ID' # Resume
websocat ws://localhost:11435/v1/shell                     # PTY shell
```

Shell resize: `{"cols":80,"rows":24}`

### Request Options

| Field | Description |
|-------|-------------|
| `stream` | `true` (default) or `false` |
| `tools` | `all`, `none`, `mcp` |
| `allowed_tools` | Comma-separated tool names |
| `disallowed_tools` | Comma-separated tool names |
| `permission_mode` | `default` or `bypassPermissions` |
| `raw_output` | Return raw stream-json from CLI |

### Errors

Ollama: `{"error":"message"}`
OpenAI: `{"error":{"message":"...","type":"...","code":"..."}}`

## Examples

```sh
./examples/ollama server.go              # Review code
./examples/openai main.go                # Explain code
./examples/generate 'http server in go'  # Generate code
./examples/websocket                     # Interactive session
./examples/auth                          # Setup JWT
```

## Security

- Shell endpoint provides full system access
- Enable `JWT_SECRET` in production
- Use reverse proxy with TLS for remote access

## Development

See CLAUDE.md.
