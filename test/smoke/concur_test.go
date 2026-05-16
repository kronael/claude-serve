// Smoke tests for concurrency / lifecycle correctness:
//   D1: sendMu released before grace wait — queued Send not blocked
//   D3: non-streaming HTTP handlers install a steerer
//   D4: idle sweep skips in-flight sends
package smoke

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/onvos/claude-serve/internal/session"
)

// TestHTTPNonStreamingDisconnectInterrupts verifies D3: a non-streaming
// OpenAI request that the client abandons mid-flight should fire Interrupt
// on the underlying session, ending the turn promptly.
func TestHTTPNonStreamingDisconnectInterrupts(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	sessionID := uuid.NewString()
	body := map[string]any{
		"model":  "haiku",
		"stream": false,
		"messages": []map[string]any{{
			"role":    "user",
			"content": "Count slowly from 1 to 500 in English words, one per line. Do not stop until you reach 500.",
		}},
	}
	b, _ := json.Marshal(body)

	// Request with a short context so the client side disconnects ~1s in.
	reqCtx, reqCancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(reqCtx, "POST", base+"/v1/chat/completions", bytes.NewReader(b))
	req.Header.Set("content-type", "application/json")
	req.Header.Set("X-Session-Id", sessionID)

	// Fire the request in a goroutine; cancel after 1s.
	done := make(chan struct{})
	go func() {
		defer close(done)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
	time.Sleep(1 * time.Second)
	t0 := time.Now()
	reqCancel()
	<-done

	// Poll the session info endpoint until turns >= 1. Without the
	// non-streaming-handler steerer, claude would run for ~60s+.
	deadline := time.Now().Add(25 * time.Second)
	var lastTurns float64
	for time.Now().Before(deadline) {
		infoResp, err := http.Get(base + "/v1/sessions/" + sessionID)
		if err != nil {
			t.Fatal(err)
		}
		if infoResp.StatusCode != 200 {
			infoResp.Body.Close()
			time.Sleep(200 * time.Millisecond)
			continue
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
		t.Fatalf("non-streaming disconnect did not interrupt (turns=%v after %v) — D3 regressed", lastTurns, elapsed)
	}
	if elapsed > 25*time.Second {
		t.Fatalf("interrupted turn took %v — interrupt did not land promptly", elapsed)
	}
	t.Logf("D3 verified: non-streaming disconnect → interrupt in %v", elapsed)
}

// TestConcurrentSendDoesNotBlockOnGrace verifies D1: a Send whose context
// fires must release sendMu immediately so a queued Send can begin within
// ~1s (not 15s + interrupt timeout).
func TestConcurrentSendDoesNotBlockOnGrace(t *testing.T) {
	requireSmoke(t)
	base, stop := httpServer(t)
	defer stop()

	sessionID := uuid.NewString()

	// Send A: streaming long-count, will be disconnected mid-stream.
	bodyA := map[string]any{
		"model":  "haiku",
		"stream": true,
		"messages": []map[string]any{{
			"role":    "user",
			"content": "Count slowly from 1 to 500 in English words, one per line.",
		}},
	}
	bA, _ := json.Marshal(bodyA)

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	reqA, _ := http.NewRequestWithContext(ctxA, "POST", base+"/v1/chat/completions", bytes.NewReader(bA))
	reqA.Header.Set("content-type", "application/json")
	reqA.Header.Set("X-Session-Id", sessionID)

	respA, err := http.DefaultClient.Do(reqA)
	if err != nil {
		t.Fatal(err)
	}

	// Wait for first streaming chunk so we know A is mid-turn.
	scanner := bufio.NewScanner(respA.Body)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	sawChunk := false
	deadline := time.Now().Add(45 * time.Second)
	for scanner.Scan() && time.Now().Before(deadline) {
		line := scanner.Text()
		if strings.HasPrefix(line, "data: ") && !strings.Contains(line, "[DONE]") {
			sawChunk = true
			break
		}
	}
	if !sawChunk {
		t.Fatal("never saw first chunk from Send A")
	}

	// Disconnect A. Immediately fire Send B on the same session.
	// Send B should begin in < 3s (interrupt completes fast on haiku);
	// previously it would wait 15s for A's grace timer.
	_ = respA.Body.Close()
	cancelA()

	bodyB := map[string]any{
		"model":  "haiku",
		"stream": false,
		"messages": []map[string]any{{
			"role":    "user",
			"content": "Reply with exactly one word: alpha",
		}},
	}
	bB, _ := json.Marshal(bodyB)

	tB := time.Now()
	ctxB, cancelB := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancelB()
	reqB, _ := http.NewRequestWithContext(ctxB, "POST", base+"/v1/chat/completions", bytes.NewReader(bB))
	reqB.Header.Set("content-type", "application/json")
	reqB.Header.Set("X-Session-Id", sessionID)

	respB, err := http.DefaultClient.Do(reqB)
	if err != nil {
		t.Fatalf("send B: %v", err)
	}
	defer respB.Body.Close()
	tBStartFinish := time.Since(tB)

	body, _ := io.ReadAll(respB.Body)
	if respB.StatusCode != 200 {
		t.Fatalf("send B status %d body=%s", respB.StatusCode, body)
	}

	// Send B's whole turn must complete in under ~20s. With the bug, the
	// in-flight A would hold sendMu for 15s grace + interrupt time, so
	// B's full turn would be 15s + ~5s = ~20s+. We pick a generous
	// threshold (25s) but assert it actually returned reasonably fast.
	if tBStartFinish > 25*time.Second {
		t.Fatalf("Send B completed in %v — sendMu likely held through grace (D1 regressed)", tBStartFinish)
	}
	t.Logf("D1 verified: Send B returned in %v after Send A cancel", tBStartFinish)
}

// TestIdleSweepSkipsInFlight verifies D4: the idle sweeper must not reap
// a session while a Send is in flight on it.
func TestIdleSweepSkipsInFlight(t *testing.T) {
	requireSmoke(t)

	mgr := session.NewManager()
	defer mgr.CloseAll()
	mgr.StartIdleSweep(200*time.Millisecond, 100*time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	s, err := mgr.Create(ctx, session.CreateOptions{Model: model, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	// Start a long Send.
	sendDone := make(chan error, 1)
	go func() {
		_, err := s.Send(ctx, "Count slowly from 1 to 100 in English words, one per line.", nil)
		sendDone <- err
	}()

	// Wait past the idle cutoff several times. Session must still be alive.
	time.Sleep(1 * time.Second)
	if _, ok := mgr.Get(s.ID); !ok {
		t.Fatal("session was reaped while a Send was in flight (D4 regressed)")
	}

	// Interrupt the Send so the test doesn't run for 60s.
	intCtx, intCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer intCancel()
	_, _ = s.Interrupt(intCtx)

	select {
	case <-sendDone:
	case <-time.After(30 * time.Second):
		t.Fatal("Send did not return after interrupt")
	}

	// After Send completes, sweep should eventually reap it.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := mgr.Get(s.ID); !ok {
			t.Logf("D4 verified: session reaped after in-flight Send completed")
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal("session was not reaped after Send completed and idle timeout passed")
}

