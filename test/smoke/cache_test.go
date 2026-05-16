// Real-claude tests for the v2.1.0 features:
//   - auto-derived session keys (history-hash → cache reuse)
//   - per-session usage exposed via /v1/sessions/{id}
//   - Prometheus /metrics endpoint
package smoke

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestAutoCacheNoHeader proves that a client which re-sends full
// history each turn (the pi / hermes / openai-python pattern) gets
// routed to the same claude session without setting X-Session-Id.
// Verified by observing cache_read_input_tokens > 0 on turn 2.
func TestAutoCacheNoHeader(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	turn := func(history []map[string]any) (sessionID string, content string, cacheReadTokens int) {
		body := map[string]any{
			"model":    "haiku",
			"stream":   false,
			"messages": history,
		}
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/chat/completions", bytes.NewReader(b))
		req.Header.Set("content-type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body2, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("status %d body=%s", resp.StatusCode, body2)
		}
		sessionID = resp.Header.Get("X-Session-Id")

		var parsed map[string]any
		if err := json.Unmarshal(body2, &parsed); err != nil {
			t.Fatal(err)
		}
		choices := parsed["choices"].([]any)
		msg := choices[0].(map[string]any)["message"].(map[string]any)
		content = msg["content"].(string)

		// Read cache_read_input_tokens from the per-session info
		// endpoint (more reliable than the OpenAI usage shape).
		info, err := http.Get(base + "/v1/sessions/" + sessionID)
		if err != nil {
			t.Fatal(err)
		}
		defer info.Body.Close()
		var sess map[string]any
		_ = json.NewDecoder(info.Body).Decode(&sess)
		usage, _ := sess["usage"].(map[string]any)
		if v, ok := usage["cache_read_input_tokens"].(float64); ok {
			cacheReadTokens = int(v)
		}
		return
	}

	// Turn 1 — fresh conversation, no X-Session-Id, no prior history.
	hist := []map[string]any{
		{"role": "user", "content": "My favorite color is blue. Acknowledge in one short sentence."},
	}
	sid1, reply1, _ := turn(hist)
	if sid1 == "" {
		t.Fatal("turn 1 had no X-Session-Id in response")
	}

	// Turn 2 — same conversation, FULL history including the assistant's
	// reply, still NO X-Session-Id header. Auto-cache should route to
	// the same session.
	hist = append(hist,
		map[string]any{"role": "assistant", "content": reply1},
		map[string]any{"role": "user", "content": "What color did I say? Reply with just the word."},
	)
	sid2, reply2, cacheRead2 := turn(hist)

	if sid2 != sid1 {
		t.Fatalf("auto-cache routed to a different session: turn1=%s turn2=%s", sid1, sid2)
	}
	if !strings.Contains(strings.ToLower(reply2), "blue") {
		t.Fatalf("session forgot prior context; reply2=%q", reply2)
	}
	if cacheRead2 == 0 {
		t.Fatalf("expected cache_read_input_tokens > 0 on turn 2 (auto-cache working); got 0")
	}
	t.Logf("auto-cache verified: same session %s, cache_read_input_tokens=%d on turn 2", sid1, cacheRead2)
}

// TestSessionUsageExposed verifies /v1/sessions/{id} carries the
// per-session billing snapshot (cost, tokens by kind).
func TestSessionUsageExposed(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	body := map[string]any{
		"model":    "haiku",
		"stream":   false,
		"messages": []map[string]any{{"role": "user", "content": "Reply: usage-snapshot"}},
	}
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/chat/completions", bytes.NewReader(b))
	req.Header.Set("content-type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	sid := resp.Header.Get("X-Session-Id")

	info, err := http.Get(base + "/v1/sessions/" + sid)
	if err != nil {
		t.Fatal(err)
	}
	defer info.Body.Close()
	var sess map[string]any
	if err := json.NewDecoder(info.Body).Decode(&sess); err != nil {
		t.Fatal(err)
	}
	usage, ok := sess["usage"].(map[string]any)
	if !ok {
		t.Fatalf("no usage in session payload: %v", sess)
	}
	cost, _ := usage["cost_usd"].(float64)
	out, _ := usage["output_tokens"].(float64)
	in, _ := usage["input_tokens"].(float64)
	if cost <= 0 || out <= 0 || in <= 0 {
		t.Fatalf("usage fields not populated: cost=%v in=%v out=%v", cost, in, out)
	}
	t.Logf("usage exposed: cost=$%.4f, %d input + %d output tokens", cost, int(in), int(out))
}

// TestPrometheusMetrics scrapes /metrics after one turn and asserts
// the counters incremented.
func TestPrometheusMetrics(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// One turn so the counters tick.
	body := map[string]any{
		"model":    "haiku",
		"stream":   false,
		"messages": []map[string]any{{"role": "user", "content": "Reply: metrics-tick"}},
	}
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/chat/completions", bytes.NewReader(b))
	req.Header.Set("content-type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	// Scrape /metrics.
	m, err := http.Get(base + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Body.Close()
	body2, _ := io.ReadAll(m.Body)
	scrape := string(body2)

	for _, want := range []string{
		`claude_serve_turns_total{model="haiku"`,
		`claude_serve_tokens_total{kind="input",model="haiku"`,
		`claude_serve_tokens_total{kind="output",model="haiku"`,
		`claude_serve_cost_usd_total{model="haiku"`,
		`claude_serve_sessions_active`,
		`claude_serve_turn_duration_seconds_bucket`,
	} {
		if !strings.Contains(scrape, want) {
			t.Fatalf("/metrics missing expected series: %s\nscrape:\n%s", want, scrape)
		}
	}
}
