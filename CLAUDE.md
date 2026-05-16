# claude-serve Architecture

## Project Layout

```
claude_serve/
├── __init__.py        # Package exports
├── __main__.py        # CLI entry point (placeholder)
├── config.py          # Config loading (env, file)
└── client/
    ├── __init__.py    # Client exports
    └── base.py        # Claude CLI subprocess client
```

## TODO: Unimplemented

- `api/` - HTTP endpoints (Ollama, OpenAI, Claude)
- `ws/` - WebSocket session management
- Server startup in __main__.py

## Patterns

### Async/Await

All I/O is async. Use `asyncio.Lock` for state mutations:

```python
async with self._lock:
    self._state = new_state
```

### Process Management

Graceful shutdown: SIGTERM, wait 5s, then SIGKILL.

```python
proc.terminate()
try:
    await asyncio.wait_for(proc.wait(), timeout=5)
except TimeoutError:
    proc.kill()
```

### Config Loading

Precedence (higher overrides lower):
1. Environment variables
2. `./.claude-serve` (local)
3. `~/.claude-serve/config` (global)

### Error Handling

Never silent failures. All errors surface with context:

```python
raise RuntimeError(f"claude CLI failed: {error}")
```

## Session States (TODO)

```
CREATED -> RUNNING -> COMPLETED
                  \-> FAILED
           \-> CLOSED (cancelled)
```

State transitions are atomic via asyncio.Lock.

## Testing

```bash
make test   # Unit tests (<5s)
make smoke  # Integration tests (TODO)
```

Mock subprocess calls, not real Claude CLI.
