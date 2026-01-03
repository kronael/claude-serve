# Architecture

## Overview

```
HTTP Request → AuthMiddleware → Server → ClaudeRunner → Claude CLI → Response
     ↓              ↓             ↓           ↓
  Ollama         JWT          Handler     exec.Cmd
  Format       Validate       Routing     Streaming
```

## Components

### Server (server.go)

HTTP server implementing Ollama API subset.

**Routes**:
- `POST /api/chat` - chat completion (streaming/sync)
- `POST /api/generate` - text generation
- `GET /api/tags` - list models
- `GET /api/version` - version info
- `POST /v1/chat/completions` - OpenAI chat (streaming SSE)
- `GET /v1/models` - OpenAI models list
- `GET /v1/sessions` - list Claude sessions
- `WS /v1/claude-stream` - Claude Code WebSocket (stream-json)
- `WS /v1/shell` - PTY shell WebSocket
- `GET /health` - health check

**Request Flow**:
1. AuthMiddleware validates JWT (if JWT_SECRET set)
2. Parse JSON request body
3. Validate required fields
4. Build prompt from messages
5. Call ClaudeRunner (stream or sync)
6. Format response as Ollama JSON

### Auth (auth.go)

JWT authentication middleware.

**Functions**:
- `AuthMiddleware(secret, handler)` - wraps handler, validates Bearer token
- `ValidateToken(token, secret)` - parse and verify JWT
- `GenerateToken(secret, expiry, email)` - create signed JWT
- `GenerateSecret(bytes)` - cryptographic random secret

**Token Claims**: exp (expiry), iat (issued at), email (optional)

**Behavior**: Empty secret disables auth (middleware passes through).

### ClaudeRunner (claude.go)

Wraps Claude Code CLI execution.

**Methods**:
- `Run(ctx, prompt)` - execute and return full output
- `Stream(ctx, prompt)` - execute and return streaming reader

**CLI Invocation**:
```
claude --print -p "prompt"
```

**Streaming**:
- Creates exec.Cmd with StdoutPipe
- Returns cmdReader (io.ReadCloser wrapper)
- cmdReader.Close() waits for command, cleans temp dir

### Config (config.go)

Environment variable loading via dotenv.

**Variables**: ADDRESS, CLAUDE_PATH, CLAUDE_TIMEOUT, CLAUDE_WORKING_DIR, JWT_SECRET

### JWT CLI (cmd/jwt/main.go)

Standalone tool for secret and token generation.

**Commands**:
- `jwt secret [-b N]` - generate N-byte secret (default 64)
- `jwt token [-e DURATION] [-m EMAIL] [SECRET]` - generate token

Secret can be passed as argument or via JWT_SECRET env var.

## Data Flow

### Streaming Chat

```
POST /api/chat (stream:true)
    ↓
handleChat() → buildPrompt(messages)
    ↓
claude.Stream(ctx, prompt)
    ↓
exec.Cmd.StdoutPipe()
    ↓
scanChunks() → ChatResponse{done:false}
    ↓
Write NDJSON + Flush
    ↓
ChatResponse{done:true}
```

### Sync Chat

```
POST /api/chat (stream:false)
    ↓
claude.Run(ctx, prompt)
    ↓
exec.Cmd.Output()
    ↓
ChatResponse{done:true}
```

## Streaming Protocol

NDJSON (newline-delimited JSON):
```json
{"model":"claude-code","message":{"role":"assistant","content":"Hello"},"done":false}
{"model":"claude-code","message":{"role":"assistant","content":""},"done":true}
```

**Chunking** (scanChunks):
- Split on: `.` `!` `?` `\n`
- Flush after each chunk
- Final empty chunk with done:true

## Error Handling

- Invalid JSON → 400 Bad Request
- Missing fields → 400 Bad Request
- Claude CLI error → 500 Internal Server Error
- Context canceled → connection closed

**Error Format**:
```json
{"error": "message"}
```
