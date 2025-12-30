# Architecture

## Overview

```
HTTP Request → Server → ClaudeRunner → Claude CLI → Response
     ↓            ↓           ↓
  Ollama      Handler     exec.Cmd
  Format      Routing     Streaming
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
1. Parse JSON request body
2. Validate required fields
3. Build prompt from messages
4. Call ClaudeRunner (stream or sync)
5. Format response as Ollama JSON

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

**Variables**: ADDRESS, CLAUDE_PATH, CLAUDE_TIMEOUT, CLAUDE_WORKING_DIR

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
