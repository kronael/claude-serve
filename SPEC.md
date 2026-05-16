# claude-serve

**Incubator** for the Go runtime that will replace the current
TypeScript `ant/src/index.ts` in arizuko. One process, two contracts:

- **MCP server** facing callers (stdio / unix socket / tcp; streaming
  via `notifications/progress`)
- **`claude` CLI** driven over its bidirectional NDJSON protocol
  (`--input-format stream-json --output-format stream-json --verbose`,
  no `-p`)

Full spec: [arizuko/specs/10/c-ant-mcp-runtime.md](../arizuko/specs/10/c-ant-mcp-runtime.md).

## Status

| Component | Status |
|---|---|
| Spec | Drafted |
| Python prototype (`ClaudeStream`, smoke tests) | To be removed |
| Go: NDJSON claude driver | TODO |
| Go: session manager | TODO |
| Go: MCP server (stdio / unix) | TODO |
| Go: ant-folder loader | TODO |
| Real-`claude` smoke harness | TODO |

The Python work under `claude_serve/` and `tests/` documented the
NDJSON protocol against real `claude` and is preserved as reference
until the Go skeleton lands. It is not the deliverable.

## Layout (target)

```
cmd/ant/main.go              — CLI entrypoint
internal/claude/             — NDJSON driver
internal/session/            — session manager, resume, lifecycle
internal/mcp/                — MCP server (stdio/unix/tcp), tools
internal/folder/             — ant-folder loader
testdata/                    — captured NDJSON fixtures from real claude
test/smoke/                  — real-`claude` integration tests
```

## When this graduates

Move the packages under `arizuko/ant/` per the layout in
`b-ant-standalone.md`. This repo is then archived.
