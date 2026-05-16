# Architecture

Contributor-level explanation of how claude-serve works. For "how do I
use it" see [README.md](README.md).

## One sentence

A Go program that fronts the local `claude` CLI with three protocols
(MCP, OpenAI HTTP, Anthropic HTTP), with one session manager underneath
that keeps `claude` subprocesses alive across calls.

## Layered picture

```
                 HTTP (OpenAI or Anthropic shape)       MCP (stdio or unix)
                              │                                │
                              ▼                                ▼
                ┌──────────────────────────┐        ┌────────────────────┐
                │  internal/httpapi        │        │  internal/mcp      │
                │   /v1/chat/completions   │        │   session.send     │
                │   /v1/messages           │        │   session.interrupt│
                │   /v1/sessions/*         │        │   ...              │
                │   /metrics               │        │                    │
                └────────────┬─────────────┘        └──────────┬─────────┘
                             │                                 │
                             └───────────────┬─────────────────┘
                                             ▼
                                ┌─────────────────────────┐
                                │  internal/session       │
                                │  (Manager, Session)     │
                                │  - sendMu (per session) │
                                │  - inFlight counter     │
                                │  - orphanedResults      │
                                │  - convo-key index      │
                                │  - per-session Usage    │
                                └────────────┬────────────┘
                                             │ stdin/stdout NDJSON
                                             ▼
                                ┌─────────────────────────┐
                                │  internal/claude        │
                                │  (Driver — subprocess)  │
                                │                         │
                                │  Spawn argv:            │
                                │   --input-format        │
                                │   stream-json           │
                                │   --output-format       │
                                │   stream-json --verbose │
                                └─────────────────────────┘
```

Each layer talks only to its neighbours. The shared services
`internal/steer/` and `internal/metrics/` are leaves.

## The wire protocol claude speaks

Pinned: `claude` CLI ≥ 2.1.119. Schema is undocumented; pin the
version when building production images.

Spawn argv (no `-p`):

```
claude --input-format stream-json --output-format stream-json --verbose \
       --model <sonnet|opus|haiku> [--session-id <uuid>] [--resume <id>] \
       [--mcp-config <path>] [--permission-mode <mode>] [--add-dir <path>]...
```

Env: `CLAUDE_CODE_ENTRYPOINT=claude-serve`.

Input — one JSON object per line on stdin:

```jsonc
// user message
{"type":"user", "message":{"role":"user", "content":[{"type":"text","text":"..."}]},
 "parent_tool_use_id":null, "session_id":""}

// control request — interrupt / set_model / set_permission_mode
{"request_id":"<uuid>","type":"control_request","request":{"subtype":"interrupt"}}
```

Output — one JSON object per line on stdout:

- `system` (subtype `init`) on startup: model, session_id, tools
- `rate_limit_event` — informational
- `assistant` — `{message:{content:[{type:"thinking"|"text",...}], usage}}`,
  one per content block as it completes; same `message.id` reused,
  content array grows monotonically
- `tool_use`, `tool_result` — when claude's tools fire
- `result` (subtype `success`|`error`) — turn complete; final `result`
  text, `duration_ms`, `usage` (tokens by kind), `total_cost_usd`,
  `stop_reason`, `terminal_reason`, `session_id`
- `control_response` — matches a `control_request` by `request_id`
- `keep_alive` — heartbeat, ignored

**End-of-turn = the `result` event.** Atomic, not a timing heuristic.

Interrupt protocol: write `control_request{subtype:"interrupt"}`, wait
for the matching `control_response`, then keep draining until the
turn's `result` arrives (it may carry `terminal_reason:"interrupted"`).

Process lifecycle: close stdin → claude exits cleanly. SIGTERM
fallback with 5 s grace, then SIGKILL.

## Session model

One `claude` subprocess per session. Multiple sessions per process.

A `Session` (`internal/session/session.go`) wraps the driver with:

| Field | Purpose |
|---|---|
| `sendMu` | Serializes Send *setup* (sink install + stdin write). Released as soon as the user message is on the wire so a queued Send isn't blocked by the current turn's result wait. |
| `sinkMu`, `sink`, `orphanedResults` | The dispatch loop fans events to the current sink. When a Send returns early (caller ctx fired), it leaves an "orphan slot" so the dispatch counts the next `result` event and does NOT forward it to whatever sink is installed next. Turn ledger stays accurate; the trailing result never poisons the next caller. |
| `usedMu`, `lastUsed`, `turns`, `inFlight`, + cumulative usage fields | Per-session bookkeeping the HTTP API exposes via `/v1/sessions/{id}`. |
| `closed chan struct{}` | Closed when the dispatch goroutine exits (claude is gone). |

The `Manager` owns:
- `sessions map[string]*Session` — the active set
- `convoKeys map[string]string` — conversation-history hash → session id,
  used by auto-cache below

### Send call lifecycle

```
caller ──Send(ctx, text, onEvent)──▶ session.Send
                                          │
                                          ├── incInFlight
                                          ├── acquire sendMu
                                          ├── install sink
                                          ├── Driver.SendUserMessage(text)
                                          ├── select:
                                          │     ├── result on resultCh    → bumpTurn, return
                                          │     ├── ctx.Done              → orphanedResults++, return ctx.Err
                                          │     └── session closed        → return error
                                          ├── release sendMu, sink
                                          └── decInFlight
```

The dispatch goroutine on every event:

```
for evt := range driver.Events():
    if evt.RawType == "result" && orphanedResults > 0:
        orphanedResults--
        bumpTurn(); recordTurn(evt)
        continue
    sink(evt)
    if evt.RawType == "result" && sink installed:
        recordTurn(evt)
```

Both paths credit metrics and per-session usage. No turn is ever silently lost.

### Steering (mid-turn interrupt)

`internal/steer/steer.go` watches a caller's context. When the caller
goes away, it fires exactly one `control_request{interrupt}` on the
session. Installed by:

- HTTP streaming handlers (browser closes → ctx fires)
- HTTP non-streaming handlers (same)
- MCP `session.send` handler (MCP `notifications/cancelled` → ctx fires)

One implementation, all three surfaces use it.

### Auto-cache via conversation-history hash

Clients that don't know about `X-Session-Id` (pi, hermes, every default
OpenAI SDK consumer) re-send the full history each turn. Without help
that means a fresh `claude` subprocess and full input-token cost every
call.

`internal/httpapi/turn.go` fixes this:

- **Before the turn**: hash the prior history (all messages except the
  latest user message) → `Manager.LookupConvo`. If a session exists
  under that key, route to it; send only the latest user message
  (claude already has the prior context).
- **After the turn**: hash the post-turn history (prior + latest user +
  the assistant's reply) → `Manager.RegisterConvo`. The next request
  — whose prior is exactly this — will find the same session.

```
turn 1 in : []u1                               → key=hash([])      → new session S
turn 1 out: r1                                   register hash([u1,r1])→S
turn 2 in : [u1, r1, u2]                       → key=hash([u1,r1]) → hits S
turn 2 out: r2                                   register hash([u1,r1,u2,r2])→S
...
```

If a client edits earlier history, the hash diverges and we route to a
new session — which is correct: claude's internal state no longer
matches what the client thinks happened.

`X-Session-Id` (or `?session_id=`) still wins when set. Auto-cache is
the silent fallback.

### Idle sweep

`Manager.StartIdleSweep(idleTimeout, interval)` closes sessions with
no Send activity for at least `idleTimeout`. **In-flight sessions are
skipped** — `InFlight() > 0` means a Send is mid-flight and closing
would race the next stdin write into a closed pipe.

### Subprocess lifetime is independent of caller context

`internal/claude/driver.go` uses `exec.Command`, not
`exec.CommandContext`. The Spawn ctx is used only for spawn-time
setup. Sessions outlive any single HTTP request — that's the whole
point.

## Metering and metrics

`internal/metrics/metrics.go` exposes Prometheus counters / gauge /
histogram and a single `Record(Turn)` hook the session dispatch
calls on every `result` event (live or orphaned).

Exposed at `GET /metrics`:

| Metric | Type | Labels |
|---|---|---|
| `claude_serve_turns_total` | counter | `model`, `stop_reason` |
| `claude_serve_tokens_total` | counter | `model`, `kind` (`input` / `output` / `cache_read` / `cache_creation`) |
| `claude_serve_cost_usd_total` | counter | `model` |
| `claude_serve_turn_duration_seconds` | histogram | `model` |
| `claude_serve_sessions_active` | gauge | — |
| `claude_serve_interrupts_total` | counter | — |

Plus the Go runtime + process collectors (memory, FDs, etc.).

Per-session cumulative usage is exposed at `GET /v1/sessions/{id}` and
`GET /v1/sessions` under a `usage` key (turns, cost_usd, input /
output / cache_read / cache_creation tokens).

## The HTTP API

| Path | Method | Purpose |
|---|---|---|
| `/health` | GET | liveness |
| `/v1/models` | GET | model list (sonnet, opus, haiku) |
| `/v1/chat/completions` | POST | OpenAI shape, streaming + non-streaming |
| `/v1/messages` | POST | Anthropic shape, streaming + non-streaming |
| `/v1/sessions` | GET | list sessions with usage |
| `/v1/sessions/{id}` | GET | one session's usage + metadata |
| `/v1/sessions/{id}` | DELETE | terminate one session |
| `/metrics` | GET | Prometheus exposition |

Both message handlers accept either `content: "string"` or the modern
`content: [{type:"text", text:"..."}]` shape.

## The MCP API

| Tool | Purpose |
|---|---|
| `session.create` | spawn a claude subprocess |
| `session.list` | list active session IDs |
| `session.close` | terminate a session |
| `session.send` | send a user message; streams via `notifications/progress` |
| `session.interrupt` | issue `control_request{interrupt}` |
| `session.set_model` | live model swap |
| `session.set_permission_mode` | live permission-mode swap |

`session.send` ctx-cancel maps to interrupt via the same `steer`
helper the HTTP handlers use.

## Orthogonality rules

1. `internal/claude` only touches the subprocess. No knowledge of
   sessions, MCP, or HTTP.
2. `internal/session` only touches sessions and the driver. No
   knowledge of MCP or HTTP.
3. `internal/steer` sees a session as an `Interruptible` interface —
   no concrete coupling.
4. `internal/metrics` is a leaf — imported by `session` (recording)
   and `httpapi` (exposition). Not by anything else.
5. `internal/mcp` and `internal/httpapi` are siblings; neither imports
   the other.
6. `cmd/claude-serve/main.go` is the only place that wires concrete
   transports to the session manager. Everything else is plumbing.

## File layout

```
cmd/claude-serve/main.go        CLI entrypoint, transport wiring
internal/claude/                NDJSON driver — subprocess, events,
                                  control_request, stderr ring
internal/session/               Manager + Session — lifecycle,
                                  concurrency, conversation-key index,
                                  per-session usage
internal/mcp/                   MCP server (mark3labs/mcp-go) + unix
                                  socket transport
internal/httpapi/               OpenAI + Anthropic SSE + sessions
                                  endpoints + /metrics route
internal/steer/                 disconnect → Interrupt watcher,
                                  shared by HTTP + MCP handlers
internal/metrics/               Prometheus counters, /metrics handler
test/smoke/                     real-`claude` integration tests
```

## Limits (by design)

- Single-user, local-host. No auth on the HTTP API, no rate limits,
  no body-size limit. Bind to loopback or a unix socket.
- OpenAI / Anthropic sampling fields (`temperature`, `top_p`, `n`,
  `logprobs`, `tools`, `response_format`) are accepted but currently
  ignored. claude's own defaults apply. Wire through when a real
  workload needs them.
- Auto-cache assumes the client cooperates by re-sending the same
  history on every turn. Editing earlier turns routes to a new
  session — which is correct, but it costs a fresh prompt cache.

## Tests

`test/smoke/` runs against the real `claude` binary. Each test is
opt-in (`CLAUDE_SERVE_SMOKE=1`) and costs a few cents in haiku
tokens. As of v2.1.0: **20 tests, ~98 s under `-race`**.

Categories:

- Driver and session manager invariants (`smoke_test.go`)
- HTTP shapes (`http_test.go`) — both APIs, streaming and not
- Concurrency (`concur_test.go`) — sendMu non-blocking, idle sweep,
  disconnect interrupt
- MCP cancellation (`mcp_test.go`)
- Real-client compat (`pi_test.go`) — pi (sst) round-trip
- v2.1 features (`cache_test.go`) — auto-cache, usage exposure,
  Prometheus metrics

## Related work

claude-serve is a sibling of the ant runtime designed for arizuko —
see `arizuko/specs/10/c-ant-mcp-runtime.md` for the broader system
the same approach plugs into. Packages here may eventually migrate
into `arizuko/ant/`; until then, claude-serve ships standalone.
