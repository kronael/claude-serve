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
curl http://localhost:11435/health
curl -X POST http://localhost:11435/api/chat \
  -d '{"model":"claude-code","messages":[{"role":"user","content":"hello"}]}'
```

## Docker

```sh
docker build -t claude-serve .

# Option 1: Mount existing credentials
docker run -p 11435:11435 -v ~/.claude:/home/claude/.claude claude-serve

# Option 2: Use API key directly
docker run -p 11435:11435 -e ANTHROPIC_API_KEY=sk-... claude-serve
```

## Configuration

Environment variables or `.env` file:

| Variable | Default | Description |
|----------|---------|-------------|
| `ADDRESS` | `127.0.0.1:11435` | Server bind address |
| `CLAUDE_PATH` | `claude` | Path to Claude CLI |
| `CLAUDE_TIMEOUT` | `5m` | Request timeout |
| `CLAUDE_WORKING_DIR` | `/tmp` | Temp directory |
| `JWT_SECRET` | (empty) | JWT secret (empty = dev mode) |

## Authentication

```sh
./examples/auth
# JWT_SECRET=<secret>           # Add to .env, restart server
# export JWT_TOKEN=<token>      # Use in requests
```

When `JWT_SECRET` is set (production mode):
- All endpoints require `Authorization: Bearer <token>`
- CORS restricted to same-host origins
- WebSocket origin validation enabled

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
curl http://localhost:11435/v1/sessions                     # List sessions
curl http://localhost:11435/v1/active                       # Live sessions
websocat ws://localhost:11435/v1/claude-stream              # Interactive
websocat 'ws://localhost:11435/v1/claude-stream?resume=ID'  # Resume
websocat ws://localhost:11435/v1/shell                      # PTY shell
```

Shell resize: `{"cols":80,"rows":24}`

Session file access via WebDAV at `/v1/sessions/{id}/files/`:
```sh
# Session ID shown on WebSocket connect
curl http://localhost:11435/v1/sessions/abc123/files/       # List files
curl http://localhost:11435/v1/sessions/abc123/files/out.txt         # GET
curl -X PUT -d 'content' .../files/input.txt                         # PUT
curl -X DELETE .../files/old.txt                                     # DELETE
```

### Health

```sh
curl http://localhost:11435/health
# {"status":"ok","claude":"/usr/local/bin/claude"}
# {"status":"degraded","error":"claude cli not found"}
```

### Docs

Swagger UI at http://localhost:11435/docs/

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

- Shell endpoint (`/v1/shell`) provides full system access
- Enable `JWT_SECRET` in production
- CORS: dev mode allows all origins, production restricts to same-host
- WebSocket: validates origin header when auth enabled (non-browser OK)
- Use reverse proxy with TLS for remote access
- Container runs as non-root user

## Development

See CLAUDE.md.

## License

[GPL-3.0](LICENSE)
