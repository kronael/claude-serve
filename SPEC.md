# claude-serve

Go proxy exposing Claude Code CLI as Ollama-compatible API.

## Problem

- Claude Code CLI has no HTTP API
- External tools expect Ollama API format
- No way to integrate Claude Code into existing LLM pipelines

## Solution

HTTP server that:
- Accepts Ollama API requests
- Translates to Claude Code CLI calls
- Streams responses back in Ollama format

## API Endpoints

```
POST /api/chat        # chat completion (streaming/sync)
POST /api/generate    # text generation (sync only)
GET  /api/tags        # list available models
GET  /api/version     # version info
GET  /health          # health check
```

## Request/Response Formats

### Chat Request
```json
{
  "model": "claude-code",
  "messages": [
    {"role": "system", "content": "..."},
    {"role": "user", "content": "..."}
  ],
  "stream": true
}
```

### Chat Response (streaming)
```json
{"model":"claude-code","message":{"role":"assistant","content":"chunk"},"done":false}
{"model":"claude-code","message":{"role":"assistant","content":""},"done":true}
```

### Chat Response (sync)
```json
{"model":"claude-code","message":{"role":"assistant","content":"full"},"done":true}
```

### Error Response
```json
{"error": "message"}
```

## Models

- `claude-code` - default
- `claude-code:opus` - force opus
- `claude-code:sonnet` - force sonnet

## Not Implemented

- Model management (pull, push, create, delete)
- Embeddings
- Keep-alive

## Success Criteria

1. `curl localhost:11435/api/chat` returns streamed response
2. Works with ollama client libraries
3. Streaming works correctly
4. Proper error handling for CLI failures
5. Graceful shutdown completes pending requests
