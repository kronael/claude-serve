# Architecture

## Overview

```
┌─────────────────────────────────────────────────────────────┐
│                      HTTP Server                             │
│ ┌────────────┐  ┌──────────────┐  ┌────────┐  ┌──────────┐  │
│ │CORSMiddle- │→ │AuthMiddleware│→ │ Router │→ │ Handlers │  │
│ │   ware     │  │ (JWT/HMAC)   │  │        │  │          │  │
│ └────────────┘  └──────────────┘  └────────┘  └────┬─────┘  │
└────────────────────────────────────────────────────┼────────┘
                                                  │
              ┌───────────────────────────────────┼───────────┐
              │                                   ▼           │
              │  ┌──────────────┐   ┌──────────────────────┐  │
              │  │ ClaudeRunner │ → │     Claude CLI       │  │
              │  │  (exec.Cmd)  │   │   (subprocess)       │  │
              │  └──────────────┘   └──────────────────────┘  │
              │                                               │
              │  Temp directories: CLAUDE_WORKING_DIR/claude-*│
              └───────────────────────────────────────────────┘
```

## Components

### server.go - HTTP/WebSocket Handlers

Routes:
- `POST /api/chat` - Ollama chat (streaming NDJSON)
- `POST /api/generate` - Ollama generate
- `GET /api/tags`, `/api/version` - Ollama metadata
- `POST /v1/chat/completions` - OpenAI chat (streaming SSE)
- `GET /v1/models` - OpenAI models
- `GET /health` - Health check (verifies Claude CLI availability)
- `GET /docs/` - Swagger UI
- `GET /openapi.json` - OpenAPI spec

### websocket.go - WebSocket Handlers

Routes:
- `WS /v1/claude-stream` - Interactive Claude session (stream-json in/out)
- `WS /v1/shell` - PTY shell (xterm.js compatible)
- `GET /v1/sessions` - List resumable sessions
- `GET /v1/active` - List active WebSocket sessions

Session storage: `~/.claude/projects/<cwd-path>/*.jsonl`

### claude.go - CLI Wrapper

Methods:
- `Run(ctx, prompt, opts)` - Sync execution, returns string
- `Stream(ctx, prompt, opts)` - Streaming, returns io.ReadCloser
- `StreamJSON(ctx, prompt, opts)` - Raw stream-json output

Each call creates temp dir, cleaned on close via `cmdReader.Close()`.
WebSocket sessions create `claude-ws-*` dirs, cleaned via `ClaudeSession.Close()`.

### auth.go - JWT Middleware

- Validates `Authorization: Bearer <token>` header
- HMAC-SHA256 signing with `JWT_SECRET`
- Empty secret disables auth (passes all requests)

### server.go - CORS Middleware

- Dev mode (no JWT_SECRET): allows all origins
- Production mode: allows same-host origins only
- Handles OPTIONS preflight with 24h cache

### config.go - Environment Loading

Loads from environment or `.env` file via godotenv.

### JWT Subcommand

```sh
./main jwt secret           # Generate 64-byte base64 secret
./main jwt token <secret>   # Generate 1-year token
./main jwt token -e 24h     # Custom expiry
```

## Data Flow

### Streaming (Ollama)

```
Request → buildPrompt(messages) → ClaudeRunner.Stream()
                                        │
                                        ▼
                               exec.Cmd.StdoutPipe()
                                        │
                                        ▼
                               scanChunks (split on .!?\n)
                                        │
                                        ▼
                               NDJSON lines + Flush
```

### Streaming (OpenAI)

Same as Ollama but output formatted as SSE:
```
data: {"choices":[{"delta":{"content":"..."}}]}
data: [DONE]
```

### WebSocket (claude-stream)

```
Client                          Server
   │                               │
   │──── text message ────────────→│
   │                               │─→ stdin of claude --print --input-format stream-json
   │                               │
   │←── NDJSON lines ─────────────│←─ stdout (stream-json)
   │                               │
```

Resume with `?resume=<id>` passes `--resume <id>` to CLI.

### WebSocket (shell)

```
Client                          Server
   │                               │
   │──── keystrokes ──────────────→│─→ PTY stdin
   │←── terminal output ──────────│←─ PTY stdout
   │                               │
   │──── {"cols":80,"rows":24} ───→│─→ pty.Setsize()
```

## Error Handling

| Scenario | Response |
|----------|----------|
| Invalid JSON | 400 `{"error":"invalid json: ..."}` |
| Missing fields | 400 `{"error":"messages required"}` |
| Auth failure | 401 `{"error":"invalid token"}` |
| Claude CLI error | 500 with stderr message |
| Context canceled | Connection closed |

OpenAI format uses nested error object:
```json
{"error":{"message":"...","type":"server_error","code":"server_error"}}
```

## Concurrency

- Each HTTP request runs independent Claude subprocess
- WebSocket sessions maintain single long-lived subprocess
- Temp directories isolated per request/session
- Graceful shutdown: 30s timeout for HTTP, active processes killed
