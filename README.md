# claude-serve

**Plain English:** a tiny program that lets your apps talk to the
`claude` CLI as if it were ChatGPT or the Anthropic API.

Most AI tools (chat front-ends, code assistants, agent frameworks) speak
one of two well-known languages: the **OpenAI** way or the **Anthropic**
way. `claude-serve` listens on your computer in both of those languages
and translates the conversation to `claude` running locally. The tool
thinks it's talking to a cloud service; it's really talking to claude
on your machine — which already knows your files, your projects, and
the tools you've configured.

That's it. No magic.

---

## Get it running

You need:

- **Go ≥ 1.25** (to build)
- **`claude` CLI** installed and logged in (tested against 2.1.119)

Then:

```sh
git clone https://github.com/onvos/claude-serve
cd claude-serve
make build              # → tmp/claude-serve (one ~8 MB binary)
./tmp/claude-serve --http=:11435
```

You'll see:

```
claude-serve: HTTP listening on :11435
```

That's it. Leave it running. Point any app you like at
`http://localhost:11435`.

To stop it, hit `Ctrl+C`.

---

## Try it from the command line

In another terminal:

```sh
curl http://localhost:11435/v1/chat/completions \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","messages":[{"role":"user","content":"Say hi."}]}'
```

You'll get a JSON blob back with claude's answer. Add `"stream":true`
to get the answer one token at a time as it's written.

That's all you need. The rest of this page shows how to wire specific
apps so they use claude-serve instead of the cloud.

---

## Wire it to real apps

### `openai` Python SDK — any tool that uses it

```python
from openai import OpenAI

client = OpenAI(
    base_url="http://localhost:11435/v1",
    api_key="not-needed",          # claude-serve has no auth
)

reply = client.chat.completions.create(
    model="haiku",
    messages=[{"role": "user", "content": "What's the capital of Japan?"}],
)
print(reply.choices[0].message.content)
```

Set `OPENAI_BASE_URL=http://localhost:11435/v1` and
`OPENAI_API_KEY=not-needed` and *anything* that defaults to the SDK
will work.

### `anthropic` Python SDK

```python
import anthropic

client = anthropic.Anthropic(
    base_url="http://localhost:11435",
    api_key="not-needed",
)

reply = client.messages.create(
    model="haiku",
    max_tokens=128,
    messages=[{"role": "user", "content": "Write me one haiku about pipes."}],
)
print(reply.content[0].text)
```

### pi (sst's CLI coding agent)

Pi reads providers from `~/.pi/agent/models.json`. Open that file
(create it if missing) and add an entry:

```jsonc
{
  "providers": {
    "claude-serve": {
      "baseUrl": "http://localhost:11435/v1",
      "api": "openai-completions",
      "apiKey": "not-needed",
      "models": [
        {"id": "haiku",  "name": "Claude Haiku via claude-serve",  "contextWindow": 200000, "maxTokens": 8000},
        {"id": "sonnet", "name": "Claude Sonnet via claude-serve", "contextWindow": 200000, "maxTokens": 8000}
      ]
    }
  }
}
```

Then:

```sh
pi --provider claude-serve --model haiku -p "your prompt"
```

### hermes (Nous Research's agent)

Hermes lets you route any of its providers through a custom URL.
The easiest hook is its OpenRouter overlay:

```sh
export OPENROUTER_BASE_URL=http://localhost:11435/v1
export OPENROUTER_API_KEY=not-needed
hermes chat --provider openrouter -m haiku -q "your prompt"
```

### Other tools

The pattern is always the same:

- **OpenAI-shaped clients** (Continue, Cline, aider, openai-python,
  any IDE plugin that asks for a "base URL"): set the URL to
  `http://localhost:11435/v1` and the key to *any non-empty string*.
- **Anthropic-shaped clients**: set the URL to `http://localhost:11435`
  and the key to *any non-empty string*.

Pick `haiku`, `sonnet`, or `opus` as the model.

---

## Keep the conversation going (memory + caching)

claude-serve does this automatically. When a client re-sends the full
history each turn (pi, hermes, the OpenAI SDK, basically everyone),
claude-serve **hashes the prior conversation** and routes the same
conversation to the same `claude` subprocess. Same subprocess →
prompt cache works → you stop paying full input cost on every turn.

You can also pin sessions explicitly with `X-Session-Id`. It wins over
the auto-cache when set:

```sh
SID=$(uuidgen)

# Turn 1
curl http://localhost:11435/v1/chat/completions \
  -H "X-Session-Id: $SID" \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","messages":[{"role":"user","content":"My favorite color is blue."}]}'

# Turn 2 — same session, claude remembers
curl http://localhost:11435/v1/chat/completions \
  -H "X-Session-Id: $SID" \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","messages":[{"role":"user","content":"What color did I say?"}]}'
```

You can also inspect or delete sessions:

```sh
curl http://localhost:11435/v1/sessions                # list all
curl http://localhost:11435/v1/sessions/$SID           # one session's info
curl -X DELETE http://localhost:11435/v1/sessions/$SID # close it
```

Sessions auto-close after 30 minutes of no use. Override with
`--idle-timeout=2h` (or whatever).

### Watching the cost

claude-serve tracks every token and dollar claude bills it for, per
session and globally:

```sh
curl http://localhost:11435/v1/sessions       # all sessions with usage
curl http://localhost:11435/metrics           # Prometheus exposition
```

The Prometheus endpoint exposes `claude_serve_turns_total`,
`claude_serve_tokens_total{kind="…"}` (input / output / cache_read /
cache_creation), `claude_serve_cost_usd_total`,
`claude_serve_turn_duration_seconds` (histogram),
`claude_serve_sessions_active`, and `claude_serve_interrupts_total`.

---

## Stop a long answer (interrupt / steering)

If you close the connection mid-stream, claude-serve sends an
**interrupt** to the underlying claude session — same wire-level
interrupt the Anthropic Agent SDK and the VS Code chat panel use.
The half-finished answer ends right away instead of running to
completion and burning tokens.

This is automatic. Just close the connection (Ctrl+C the client,
close the browser tab, abort the fetch, etc.).

---

## The MCP side

If you want MCP (Model Context Protocol) instead of HTTP, run with a
unix socket:

```sh
./tmp/claude-serve --socket=/tmp/cs.sock
```

Tools exposed: `session.create`, `session.list`, `session.close`,
`session.send` (streaming), `session.interrupt`, `session.set_model`,
`session.set_permission_mode`. Any MCP client (Inspector, Claude
Desktop, your own) can drive it.

Run both at once:

```sh
./tmp/claude-serve --http=:11435 --socket=/tmp/cs.sock
```

---

## What's next

- **Larger client compat surface** — `temperature`, `top_p`, `tools`,
  `response_format`, etc. are accepted today but currently ignored.
  These wire through once a real workload needs them.

See [CHANGELOG.md](CHANGELOG.md) for what's shipped and
[ARCHITECTURE.md](ARCHITECTURE.md) for how it actually works under the
hood.

---

## License

GPL-3.0. See [LICENSE](LICENSE).
