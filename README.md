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

Create `.env` file (optional, defaults work for standard Claude CLI):

```sh
ADDRESS=127.0.0.1:11435
CLAUDE_PATH=claude
CLAUDE_TIMEOUT=5m
CLAUDE_WORKING_DIR=/tmp
```

## API

### Chat (streaming)

```sh
curl -X POST http://localhost:11435/api/chat \
  -H "Content-Type: application/json" \
  -d '{"model":"claude-code","messages":[{"role":"user","content":"Hello"}]}'
```

### Chat (sync)

```sh
curl -X POST http://localhost:11435/api/chat \
  -H "Content-Type: application/json" \
  -d '{"model":"claude-code","messages":[{"role":"user","content":"Hello"}],"stream":false}'
```

### Generate

```sh
curl -X POST http://localhost:11435/api/generate \
  -H "Content-Type: application/json" \
  -d '{"model":"claude-code","prompt":"Write a haiku"}'
```

### List models

```sh
curl http://localhost:11435/api/tags
```

### Health check

```sh
curl http://localhost:11435/health
```

## OpenAI API (/v1)

### Chat completions

```sh
curl -X POST http://localhost:11435/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{"model":"claude-code","messages":[{"role":"user","content":"Hello"}]}'
```

### List models

```sh
curl http://localhost:11435/v1/models
```
