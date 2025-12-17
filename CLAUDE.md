# claude-serve

Go HTTP server wrapping Claude Code CLI as Ollama-compatible API.

## Structure

```
main.go        # Entry, signal handling, graceful shutdown (30s)
server.go      # HTTP handlers, Ollama API routes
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

## Ollama Compatibility

Implements subset:
- POST /api/chat (streaming default, sync with stream:false)
- POST /api/generate (sync only)
- GET /api/tags, /api/version, /health

Not implemented: model management, embeddings, keep-alive.

## Testing

E2E tests in `tests/e2e_test.go`. Mark slow tests:
```go
if testing.Short() { t.Skip("e2e") }
```
