# claude-serve

Go HTTP server wrapping Claude Code CLI as Ollama and OpenAI compatible API.

## Structure

```
main.go        # Entry, signal handling, graceful shutdown (30s)
server.go      # HTTP handlers, Ollama + OpenAI API routes
websocket.go   # WebSocket handlers: claude-stream, shell, sessions
claude.go      # CLI wrapper, cmdReader for streaming
config.go      # Env loading via dotenv
```

## Development

```sh
make build     # Debug binary → ./tmp/main
make release   # Stripped binary
make test      # Fast unit tests (-short)
make smoke     # All tests including e2e
make lint      # go vet + staticcheck
```

## Key Patterns

**Streaming**: exec.Cmd.StdoutPipe() with scanChunks splitter.
Splits on `.` `!` `?` `\n` for natural streaming.

**Context**: All handlers pass request context to ClaudeRunner for cancellation.

**Temp dirs**: Each request creates temp dir in CLAUDE_WORKING_DIR, cleaned on close.

**Error handling**: ClaudeError wraps exec.ExitError with stderr message.

## API Compatibility

**Ollama** (`/api/*`):
- POST /api/chat, /api/generate
- GET /api/tags, /api/version

**OpenAI** (`/v1/*`):
- POST /v1/chat/completions (streaming SSE)
- GET /v1/models

**Claude Code**:
- GET /v1/sessions (list sessions for cwd)
- WS /v1/claude-stream?session=<id> (resume session)
- WS /v1/shell (PTY shell for xterm.js)
- Resize: `{"cols":80,"rows":24}`

Not implemented: model management, embeddings, keep-alive.

## Testing

E2E tests in `tests/e2e_test.go`. Mark slow tests:
```go
if testing.Short() { t.Skip("e2e") }
```
