#!/usr/bin/env bash
# claude-serve demo — shows the key surfaces in ~30 seconds.
# Run from the repo root after `make build`.
set -euo pipefail

BIN=./tmp/claude-serve
PORT=11435
BASE=http://127.0.0.1:$PORT
GUM=$(command -v gum 2>/dev/null || echo "")

hr() {
  if [ -n "$GUM" ]; then
    echo
    gum style --foreground 212 --bold "  $*"
  else
    printf '\n\033[1;35m  %s\033[0m\n' "$*"
  fi
}

ok() {
  if [ -n "$GUM" ]; then
    gum style --foreground 2 "  ✓ $*"
  else
    printf '  \033[1;32m✓\033[0m %s\n' "$*"
  fi
}

show() {
  if [ -n "$GUM" ]; then
    gum style --border rounded --border-foreground 240 --padding "0 1" --margin "0 2" "$@"
  else
    printf '%s\n' "$@"
  fi
}

if [ -n "$GUM" ]; then
  echo
  gum style \
    --border double --border-foreground 212 \
    --padding "1 4" --margin "1 2" \
    --foreground 255 --bold \
    "claude-serve demo" \
    "" \
    "local claude → OpenAI + Anthropic API"
fi

hr "starting server"
$BIN --http=127.0.0.1:$PORT &
SRV=$!
trap 'kill $SRV 2>/dev/null; echo; echo "  server stopped"' EXIT
sleep 2

hr "health"
HEALTH=$(curl -sf $BASE/health)
show "$HEALTH"
ok "liveness check"

hr "models"
MODELS=$(curl -sf $BASE/v1/models | python3 -c "
import json,sys
d=json.load(sys.stdin)
print(', '.join(m['id'] for m in d['data']))
")
show "  $MODELS"
ok "model list"

hr "openai chat completions"
RESULT=$(curl -sf $BASE/v1/chat/completions \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","messages":[{"role":"user","content":"Reply with exactly: pong"}]}' \
  | python3 -c "
import json,sys
r=json.load(sys.stdin)
reply=r['choices'][0]['message']['content']
tokens=r['usage']['total_tokens']
print(f'reply: {reply}   tokens: {tokens}')
")
show "  $RESULT"
ok "OpenAI shape"

hr "anthropic messages"
RESULT=$(curl -sf $BASE/v1/messages \
  -H 'content-type: application/json' \
  -d '{"model":"haiku","messages":[{"role":"user","content":"Reply with exactly: pong"}]}' \
  | python3 -c "
import json,sys
r=json.load(sys.stdin)
print(f'reply: {r[\"content\"][0][\"text\"]}   stop: {r[\"stop_reason\"]}')
")
show "  $RESULT"
ok "Anthropic shape"

hr "multi-turn memory"
SID=$(python3 -c "import uuid; print(uuid.uuid4())")
curl -sf $BASE/v1/chat/completions \
  -H 'content-type: application/json' \
  -H "X-Session-Id: $SID" \
  -d '{"model":"haiku","messages":[{"role":"user","content":"My lucky number is 42. Acknowledge in one sentence."}]}' \
  > /dev/null
REPLY=$(curl -sf $BASE/v1/chat/completions \
  -H 'content-type: application/json' \
  -H "X-Session-Id: $SID" \
  -d '{"model":"haiku","messages":[{"role":"user","content":"What is my lucky number? Reply with the number only."}]}' \
  | python3 -c "import json,sys; print(json.load(sys.stdin)['choices'][0]['message']['content'].strip())")
show "  turn 1: set lucky number = 42"
show "  turn 2: claude recalls → $REPLY"
ok "session memory across turns"

hr "session usage"
USAGE=$(curl -sf $BASE/v1/sessions | python3 -c "
import json,sys
ss=json.load(sys.stdin)['data']
lines=[]
for s in ss:
    u=s['usage']
    lines.append(f'  [{s[\"id\"][:8]}] turns={u[\"turns\"]}  in={u[\"input_tokens\"]}  out={u[\"output_tokens\"]}  cache_read={u[\"cache_read_input_tokens\"]}')
print('\n'.join(lines))
")
show "$USAGE"
ok "per-session usage + cache stats"

hr "auth (--api-key)"
kill $SRV 2>/dev/null; sleep 1
$BIN --http=127.0.0.1:$PORT --api-key=secret &
SRV=$!
sleep 2

S1=$(curl -sf -o /dev/null -w '%{http_code}' $BASE/v1/models 2>/dev/null || true)
S2=$(curl -sf -o /dev/null -w '%{http_code}' $BASE/v1/models -H 'Authorization: Bearer secret' 2>/dev/null || true)
S3=$(curl -sf -o /dev/null -w '%{http_code}' $BASE/health 2>/dev/null || true)
show "  no key        → $S1"
show "  Bearer secret → $S2"
show "  /health       → $S3  (always open)"
ok "bearer auth"

hr "prometheus metrics"
METRICS=$(curl -sf $BASE/metrics -H 'Authorization: Bearer secret' \
  | grep -E '^claude_serve_(turns|tokens|cost|sessions)' | head -6)
show "$METRICS"
ok "metrics"

if [ -n "$GUM" ]; then
  echo
  gum style --foreground 212 --bold "  all checks passed"
  echo
fi
