# claude-serve

Go HTTP server wrapping Claude Code CLI as Ollama and OpenAI compatible API.

## Requirements

- Go 1.23+
- Claude Code CLI installed and authenticated

## Installation

```sh
make build
```

Binary: `./tmp/main`

## Usage

```sh
./tmp/main
```

Default: http://127.0.0.1:11435

## Configuration

Create `.env` file (optional):

```sh
ADDRESS=127.0.0.1:11435
CLAUDE_PATH=claude
CLAUDE_TIMEOUT=5m
CLAUDE_WORKING_DIR=/tmp
```

## API

### Ollama (`/api/*`)

```sh
# Chat (streaming by default)
curl -X POST http://localhost:11435/api/chat \
  -d '{"model":"claude-code","messages":[{"role":"user","content":"Hello"}]}'

# Chat (sync)
curl -X POST http://localhost:11435/api/chat \
  -d '{"model":"claude-code","messages":[...],"stream":false}'

# Generate
curl -X POST http://localhost:11435/api/generate \
  -d '{"model":"claude-code","prompt":"Write a haiku"}'

# List models
curl http://localhost:11435/api/tags
```

### OpenAI (`/v1/*`)

```sh
# Chat completions (streaming SSE)
curl -X POST http://localhost:11435/v1/chat/completions \
  -d '{"model":"claude-code","messages":[{"role":"user","content":"Hello"}]}'

# List models
curl http://localhost:11435/v1/models
```

### Claude Code (`/v1/*`)

```sh
# List sessions for current working directory
curl http://localhost:11435/v1/sessions
```

**WebSocket endpoints:**

- `ws://localhost:11435/v1/claude-stream` - Claude Code streaming
  - Query: `?session=<id>` to resume session
  - Send: JSON messages, receive: stream-json output
- `ws://localhost:11435/v1/shell` - PTY shell for xterm.js
  - Resize: `{"cols":80,"rows":24}`

### Health

```sh
curl http://localhost:11435/health
```

## Development

See CLAUDE.md for build commands and patterns.
