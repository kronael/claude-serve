# claude-serve

Go proxy exposing Claude Code CLI as HTTP API.

## Problem

- Claude Code CLI has no HTTP API
- External tools expect OpenAI/Ollama API formats
- No way to build web UIs for Claude Code

## Solution

HTTP server with three API layers:
1. **Ollama API** (`/api/*`) - compatibility with ollama clients
2. **OpenAI API** (`/v1/*`) - compatibility with OpenAI clients
3. **Claude Code API** (`/cc/*`) - full Claude Code features via WebSocket

## API Layers

### Layer 1: Ollama Compatibility (`/api/*`)

Simple one-shot requests, no tool visibility.

```
POST /api/chat        # chat completion (streaming/sync)
POST /api/generate    # text generation (sync only)
GET  /api/tags        # list models
GET  /api/version     # version info
```

### Layer 2: OpenAI Compatibility (`/v1/*`)

Standard OpenAI chat completions format.

```
POST /v1/chat/completions   # OpenAI-format chat
GET  /v1/models             # list models
```

**Request:**
```json
{
  "model": "claude-code",
  "messages": [{"role": "user", "content": "Hello"}],
  "stream": true
}
```

**Response (streaming):**
```
data: {"choices":[{"delta":{"content":"Hi"}}]}
data: {"choices":[{"delta":{"content":"!"}}]}
data: [DONE]
```

### Layer 3: Claude Code Full (`/cc/*`)

WebSocket API exposing full Claude Code capabilities.

```
WS   /cc/stream             # bidirectional streaming
POST /cc/sessions           # create session
GET  /cc/sessions/:id       # get session info
POST /cc/sessions/:id/input # send input to session
```

**WebSocket Protocol:**

Client → Server:
```json
{"type": "user_message", "content": "List files"}
{"type": "tool_approval", "tool_use_id": "xxx", "approved": true}
{"type": "abort"}
```

Server → Client:
```json
{"type": "init", "session_id": "xxx", "tools": [...]}
{"type": "assistant", "content": "I'll list...", "tool_use": {...}}
{"type": "tool_result", "tool_use_id": "xxx", "output": "..."}
{"type": "permission_request", "tool": "Bash", "command": "rm -rf /"}
{"type": "result", "content": "Done", "usage": {...}}
{"type": "error", "message": "..."}
```

## Session Management

Sessions persist Claude Code conversation state.

```
POST /cc/sessions
  → {"session_id": "uuid", "created_at": "..."}

GET /cc/sessions/:id
  → {"session_id": "...", "turns": 5, "model": "opus"}

DELETE /cc/sessions/:id
  → {"deleted": true}
```

Resume via WebSocket:
```json
{"type": "resume", "session_id": "previous-uuid"}
```

## Permission Modes

| Mode | Behavior |
|------|----------|
| `default` | Server sends permission_request, waits for approval |
| `bypassPermissions` | All tools auto-approved (dangerous) |
| `plan` | Read-only, no writes |

Set via query param: `?permission_mode=default`

## CLI Integration

Uses `claude` CLI with stream-json format:

```sh
claude --print \
  --output-format stream-json \
  --input-format stream-json \
  --verbose \
  --permission-mode default
```

Bidirectional communication via stdin/stdout pipes.

## Models

- `claude-code` / `claude-opus-4-5-20251101` - default opus
- `claude-code:sonnet` / `claude-sonnet-4-5-20250929` - sonnet
- `claude-code:haiku` / `claude-haiku-4-5-20251001` - haiku

## Not Implemented

- Model management (pull, push, create, delete)
- Embeddings
- Fine-tuning
- Assistants API

## Success Criteria

1. Ollama clients work unchanged
2. OpenAI clients work with model name change
3. WebSocket enables full Claude Code web UI
4. Tool calls visible and approvable
5. Sessions resumable across connections
6. Graceful handling of CLI crashes
