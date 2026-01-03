# claude-serve

Go HTTP server wrapping Claude Code CLI as Ollama and OpenAI compatible API.

## Requirements

- Go 1.23+
- Claude Code CLI installed and authenticated

## Quick Start

```sh
make build
./tmp/main
```

Server runs at http://127.0.0.1:11435

## Configuration

Environment variables or `.env` file:

| Variable | Default | Description |
|----------|---------|-------------|
| `ADDRESS` | `127.0.0.1:11435` | Server address |
| `CLAUDE_PATH` | `claude` | Path to Claude CLI |
| `CLAUDE_TIMEOUT` | `5m` | Request timeout |
| `CLAUDE_WORKING_DIR` | `/tmp` | Working directory |
| `JWT_SECRET` | (empty) | JWT secret (empty = no auth) |

## Examples

```sh
./examples/ollama server.go              # review code
./examples/openai main.go                # explain code
./examples/generate 'http server in go'  # generate code
./examples/websocket                     # interactive session
./examples/auth                          # setup jwt auth
```

With authentication:
```sh
export JWT_TOKEN=$(./tmp/jwt token $JWT_SECRET)
./examples/ollama server.go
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

### OpenAI (`/v1/*`)

```sh
curl http://localhost:11435/v1/models
curl -X POST http://localhost:11435/v1/chat/completions \
  -d '{"model":"claude-code","messages":[{"role":"user","content":"hello"}]}'
```

### WebSocket

```sh
curl http://localhost:11435/v1/sessions
websocat ws://localhost:11435/v1/claude-stream
websocat ws://localhost:11435/v1/shell
```

### Options

All endpoints accept: `stream`, `tools`, `allowed_tools`, `disallowed_tools`,
`permission_mode`, `raw_output`. See Claude CLI docs for values.

### Documentation

```sh
curl http://localhost:11435/openapi.json   # OpenAPI spec
open http://localhost:11435/docs/          # Swagger UI
```

## Development

See CLAUDE.md.
