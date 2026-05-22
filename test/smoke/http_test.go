// Real-`claude` smoke tests for the HTTP adapter. Opt-in via:
//
//	CLAUDE_SERVE_SMOKE=1 go test -count=1 ./test/smoke -v -timeout 5m -run HTTP
package smoke

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/onvos/claude-serve/internal/httpapi"
	"github.com/onvos/claude-serve/internal/session"
)

func httpServer(t *testing.T) (baseURL string, stop func()) {
	t.Helper()
	mgr := session.NewManager()
	// Use t.TempDir() for all sessions to keep claude out of the test
	// directory (which contains files that confuse it into tool-using
	// loops). The probe in test/probe/ uses a similarly clean cwd.
	srv := httpapi.New(mgr, "127.0.0.1:0", false, "")
	srv.SetDefaultCwd(t.TempDir())

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = (&http.Server{Handler: srv}).Serve(ln) }()

	return "http://" + ln.Addr().String(), func() {
		_ = ln.Close()
		mgr.CloseAll()
	}
}

func TestHTTPHealth(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	resp, err := http.Get(base + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !bytes.Contains(body, []byte(`"ok"`)) {
		t.Fatalf("health body: %s", body)
	}
}

func TestHTTPModels(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	resp, err := http.Get(base + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !bytes.Contains(body, []byte(`"haiku"`)) {
		t.Fatalf("models body: %s", body)
	}
}

func TestHTTPOpenAINonStreaming(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	body := map[string]any{
		"model":    "haiku",
		"stream":   false,
		"messages": []map[string]any{{"role": "user", "content": "Reply with exactly: pong"}},
	}
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/chat/completions", bytes.NewReader(b))
	req.Header.Set("content-type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d body=%s", resp.StatusCode, respBody)
	}

	var parsed map[string]any
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		t.Fatalf("parse: %v body=%s", err, respBody)
	}
	choices, _ := parsed["choices"].([]any)
	if len(choices) == 0 {
		t.Fatalf("no choices: %s", respBody)
	}
	first := choices[0].(map[string]any)
	msg := first["message"].(map[string]any)
	content := msg["content"].(string)
	if !strings.Contains(strings.ToLower(content), "pong") {
		t.Fatalf("expected pong; got %q", content)
	}
}

func TestHTTPOpenAIStreaming(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	body := map[string]any{
		"model":    "haiku",
		"stream":   true,
		"messages": []map[string]any{{"role": "user", "content": "Reply with exactly: marker_xyz"}},
	}
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/chat/completions", bytes.NewReader(b))
	req.Header.Set("content-type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d body=%s", resp.StatusCode, body)
	}

	got, gotDone := parseOpenAIStream(t, resp.Body)
	if !gotDone {
		t.Fatalf("never received [DONE]; collected: %q", got)
	}
	if !strings.Contains(strings.ToLower(got), "marker_xyz") {
		t.Fatalf("expected marker_xyz in stream; got: %q", got)
	}
}

func TestHTTPAnthropicNonStreaming(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	body := map[string]any{
		"model":  "haiku",
		"stream": false,
		"messages": []map[string]any{
			{"role": "user", "content": "Reply with exactly: pong"},
		},
	}
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/messages", bytes.NewReader(b))
	req.Header.Set("content-type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d body=%s", resp.StatusCode, respBody)
	}

	var parsed map[string]any
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		t.Fatalf("parse: %v body=%s", err, respBody)
	}
	content, _ := parsed["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("no content: %s", respBody)
	}
	first := content[0].(map[string]any)
	text := first["text"].(string)
	if !strings.Contains(strings.ToLower(text), "pong") {
		t.Fatalf("expected pong; got %q", text)
	}
}

func TestHTTPAnthropicStreaming(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	body := map[string]any{
		"model":  "haiku",
		"stream": true,
		"messages": []map[string]any{
			{"role": "user", "content": "Reply with exactly: marker_xyz"},
		},
	}
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/messages", bytes.NewReader(b))
	req.Header.Set("content-type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d body=%s", resp.StatusCode, body)
	}

	text, sawMessageStop := parseAnthropicStream(t, resp.Body)
	if !sawMessageStop {
		t.Fatalf("never received message_stop; collected: %q", text)
	}
	if !strings.Contains(strings.ToLower(text), "marker_xyz") {
		t.Fatalf("expected marker_xyz; got %q", text)
	}
}

func TestHTTPMultiTurnViaSessionID(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	// Turn 1: introduce a fact, capture the session ID from the response.
	body1 := map[string]any{
		"model":    "haiku",
		"stream":   false,
		"messages": []map[string]any{{"role": "user", "content": "My favorite color is blue. Acknowledge in one short sentence."}},
	}
	b1, _ := json.Marshal(body1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req1, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/chat/completions", bytes.NewReader(b1))
	req1.Header.Set("content-type", "application/json")

	resp1, err := http.DefaultClient.Do(req1)
	if err != nil {
		t.Fatal(err)
	}
	defer resp1.Body.Close()
	if resp1.StatusCode != 200 {
		body, _ := io.ReadAll(resp1.Body)
		t.Fatalf("turn1 status %d body=%s", resp1.StatusCode, body)
	}
	sessionID := resp1.Header.Get("X-Session-Id")
	if sessionID == "" {
		t.Fatal("turn1 did not return X-Session-Id")
	}
	_, _ = io.ReadAll(resp1.Body)

	// Turn 2: ask about the fact, supplying the session ID.
	body2 := map[string]any{
		"model":    "haiku",
		"stream":   false,
		"messages": []map[string]any{{"role": "user", "content": "What did I say my favorite color was? Reply with just one word."}},
	}
	b2, _ := json.Marshal(body2)
	req2, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/chat/completions", bytes.NewReader(b2))
	req2.Header.Set("content-type", "application/json")
	req2.Header.Set("X-Session-Id", sessionID)

	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	respBody, _ := io.ReadAll(resp2.Body)
	if resp2.StatusCode != 200 {
		t.Fatalf("turn2 status %d body=%s", resp2.StatusCode, respBody)
	}
	if got := resp2.Header.Get("X-Session-Id"); got != sessionID {
		t.Fatalf("turn2 X-Session-Id = %q, want %q", got, sessionID)
	}

	var parsed map[string]any
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		t.Fatalf("parse: %v body=%s", err, respBody)
	}
	choices := parsed["choices"].([]any)
	msg := choices[0].(map[string]any)["message"].(map[string]any)
	content := strings.ToLower(msg["content"].(string))
	if !strings.Contains(content, "blue") {
		t.Fatalf("turn2 didn't recall blue (multi-turn broken); got %q", content)
	}

	// Verify the session shows >1 turn via the management endpoint.
	infoResp, err := http.Get(base + "/v1/sessions/" + sessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer infoResp.Body.Close()
	var info map[string]any
	if err := json.NewDecoder(infoResp.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	if turns, _ := info["turns"].(float64); turns < 2 {
		t.Fatalf("expected ≥ 2 turns recorded, got %v", info["turns"])
	}

	// DELETE the session and verify it's gone.
	delReq, _ := http.NewRequest("DELETE", base+"/v1/sessions/"+sessionID, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != 200 {
		t.Fatalf("delete status %d", delResp.StatusCode)
	}

	checkResp, err := http.Get(base + "/v1/sessions/" + sessionID)
	if err != nil {
		t.Fatal(err)
	}
	checkResp.Body.Close()
	if checkResp.StatusCode != 404 {
		t.Fatalf("expected 404 after delete, got %d", checkResp.StatusCode)
	}
}

func TestHTTPOpenAISteering(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	// Turn 1: kick off a long-running stream on a NAMED session, then
	// disconnect mid-stream. The steerer should fire Interrupt; the
	// session should converge to idle within a few seconds.
	sessionID := uuid.NewString()
	body := map[string]any{
		"model":  "haiku",
		"stream": true,
		"messages": []map[string]any{{
			"role":    "user",
			"content": "Count slowly from 1 to 500 in English words, one per line. Do not stop until you reach 500.",
		}},
	}
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/chat/completions", bytes.NewReader(b))
	req.Header.Set("content-type", "application/json")
	req.Header.Set("X-Session-Id", sessionID)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	// Wait until at least one assistant token has arrived, so we know
	// claude is mid-generation when we disconnect.
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	gotData := false
	deadline := time.Now().Add(60 * time.Second)
	for scanner.Scan() && time.Now().Before(deadline) {
		line := scanner.Text()
		if strings.HasPrefix(line, "data: ") && !strings.Contains(line, "[DONE]") {
			gotData = true
			break
		}
	}
	if !gotData {
		t.Fatal("never saw streaming data before steering close")
	}

	// Disconnect mid-stream. This must trigger the steerer → Interrupt
	// on the underlying session, which makes the in-flight turn end
	// promptly with terminal_reason=interrupted.
	t0 := time.Now()
	_ = resp.Body.Close()

	// Poll the session info endpoint until turns >= 1. If interrupt
	// landed, the in-flight turn ends within a few seconds (claude
	// emits its interrupted result, the session's Send returns,
	// session.turns is bumped). Without interrupt, the count-to-500
	// would take 60+ seconds.
	deadline = time.Now().Add(30 * time.Second)
	var lastTurns float64
	for time.Now().Before(deadline) {
		infoResp, err := http.Get(base + "/v1/sessions/" + sessionID)
		if err != nil {
			t.Fatal(err)
		}
		var info map[string]any
		if err := json.NewDecoder(infoResp.Body).Decode(&info); err != nil {
			infoResp.Body.Close()
			t.Fatal(err)
		}
		infoResp.Body.Close()
		lastTurns, _ = info["turns"].(float64)
		if lastTurns >= 1 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	elapsed := time.Since(t0)

	if lastTurns < 1 {
		t.Fatalf("session never registered the interrupted turn within %v — interrupt didn't land", elapsed)
	}
	if elapsed > 25*time.Second {
		t.Fatalf("interrupted turn took %v to terminate — interrupt only weakly landed (claude probably finished naturally)", elapsed)
	}
	t.Logf("steering verified: turn terminated in %v after disconnect", elapsed)
}

// TestHTTPConcurrentSameSession verifies the per-session sendMu serialization.
// Two parallel requests with the same X-Session-Id must both succeed; the
// second waits for the first to finish rather than corrupting it.
func TestHTTPConcurrentSameSession(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	sessionID := uuid.NewString()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	send := func(text string) (status int, content string, err error) {
		body := map[string]any{
			"model":    "haiku",
			"stream":   false,
			"messages": []map[string]any{{"role": "user", "content": text}},
		}
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, "POST", base+"/v1/chat/completions", bytes.NewReader(b))
		req.Header.Set("content-type", "application/json")
		req.Header.Set("X-Session-Id", sessionID)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		body2, _ := io.ReadAll(resp.Body)
		var parsed map[string]any
		if err := json.Unmarshal(body2, &parsed); err != nil {
			return resp.StatusCode, string(body2), nil
		}
		if choices, _ := parsed["choices"].([]any); len(choices) > 0 {
			if m, _ := choices[0].(map[string]any)["message"].(map[string]any); m != nil {
				if s, ok := m["content"].(string); ok {
					return resp.StatusCode, s, nil
				}
			}
		}
		return resp.StatusCode, string(body2), nil
	}

	type result struct {
		status  int
		content string
		err     error
	}
	results := make(chan result, 2)
	go func() {
		s, c, e := send("Reply with exactly one word: alpha")
		results <- result{s, c, e}
	}()
	go func() {
		s, c, e := send("Reply with exactly one word: bravo")
		results <- result{s, c, e}
	}()

	got := []result{<-results, <-results}
	for i, r := range got {
		if r.err != nil {
			t.Fatalf("req %d err: %v", i, r.err)
		}
		if r.status != 200 {
			t.Fatalf("req %d status %d body=%s", i, r.status, r.content)
		}
	}
	// Each turn should have produced exactly one expected word in its
	// own response (no interleaving / corruption).
	matched := map[string]bool{"alpha": false, "bravo": false}
	for _, r := range got {
		lower := strings.ToLower(r.content)
		for w := range matched {
			if strings.Contains(lower, w) {
				if matched[w] {
					t.Fatalf("word %q appeared in both responses (corruption)", w)
				}
				matched[w] = true
			}
		}
	}
	for w, ok := range matched {
		if !ok {
			t.Fatalf("expected word %q in some response", w)
		}
	}
}

func parseOpenAIStream(t *testing.T, body io.Reader) (full string, sawDone bool) {
	t.Helper()
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var b strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			sawDone = true
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			t.Logf("non-JSON SSE: %s", payload)
			continue
		}
		for _, c := range chunk.Choices {
			b.WriteString(c.Delta.Content)
		}
	}
	return b.String(), sawDone
}

func parseAnthropicStream(t *testing.T, body io.Reader) (full string, sawStop bool) {
	t.Helper()
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var b strings.Builder
	var lastEvent string
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			lastEvent = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			payload := strings.TrimPrefix(line, "data: ")
			if lastEvent == "message_stop" {
				sawStop = true
				continue
			}
			if lastEvent == "content_block_delta" {
				var d struct {
					Delta struct {
						Text string `json:"text"`
					} `json:"delta"`
				}
				if err := json.Unmarshal([]byte(payload), &d); err == nil {
					b.WriteString(d.Delta.Text)
				}
			}
		}
	}
	return b.String(), sawStop
}

// Compile-time guard: ensure fmt is used (avoid unused-import on test refactors).
var _ = fmt.Sprintf
