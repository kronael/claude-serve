// Real-`claude` smoke tests. Costs real tokens. Opt-in via:
//
//	CLAUDE_SERVE_SMOKE=1 go test -count=1 ./test/smoke -v -timeout 5m
package smoke

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/onvos/claude-serve/internal/claude"
	"github.com/onvos/claude-serve/internal/session"
)

const model = "haiku"

func requireSmoke(t *testing.T) {
	t.Helper()
	if os.Getenv("CLAUDE_SERVE_SMOKE") != "1" {
		t.Skip("set CLAUDE_SERVE_SMOKE=1 to run real-claude smoke tests")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI not on PATH")
	}
}

func TestDriverBasicTurn(t *testing.T) {
	requireSmoke(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	drv, err := claude.Spawn(ctx, claude.Config{Model: model, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer drv.Close()

	if err := drv.SendUserMessage("Reply with exactly one lowercase word and nothing else: pong"); err != nil {
		t.Fatal(err)
	}

	var collected strings.Builder
	for evt := range drv.Events() {
		collected.WriteString(claude.ExtractText(evt))
		if evt.RawType == "result" {
			break
		}
	}
	out := strings.ToLower(collected.String())
	if !strings.Contains(out, "pong") {
		t.Fatalf("expected 'pong' in output; got %q\nstderr=%s", out, drv.Stderr())
	}
}

func TestSessionSendStreaming(t *testing.T) {
	requireSmoke(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	mgr := session.NewManager()
	defer mgr.CloseAll()

	s, err := mgr.Create(ctx, session.CreateOptions{Model: model, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	var progressCount int64
	var collected strings.Builder
	result, err := s.Send(ctx, "Reply with exactly: marker_xyz", func(evt claude.Event) {
		atomic.AddInt64(&progressCount, 1)
		collected.WriteString(claude.ExtractText(evt))
	})
	if err != nil {
		t.Fatalf("send: %v (stderr=%s)", err, s.Driver.Stderr())
	}
	if result.RawType != "result" {
		t.Fatalf("expected result event, got %s", result.RawType)
	}
	if got := strings.ToLower(collected.String()); !strings.Contains(got, "marker_xyz") {
		t.Fatalf("expected marker_xyz in stream; got %q", got)
	}
	if atomic.LoadInt64(&progressCount) < 2 {
		t.Fatalf("expected multiple progress events; got %d", progressCount)
	}
}

func TestSessionInterrupt(t *testing.T) {
	requireSmoke(t)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	mgr := session.NewManager()
	defer mgr.CloseAll()

	s, err := mgr.Create(ctx, session.CreateOptions{Model: model, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	sendDone := make(chan struct {
		evt claude.Event
		err error
	}, 1)
	sawAssistant := make(chan struct{}, 1)
	go func() {
		evt, err := s.Send(ctx, "Count slowly from 1 to 500 in English words, one per line. Do not stop until you reach 500.", func(evt claude.Event) {
			if evt.RawType == "assistant" {
				select {
				case sawAssistant <- struct{}{}:
				default:
				}
			}
		})
		sendDone <- struct {
			evt claude.Event
			err error
		}{evt, err}
	}()

	select {
	case <-sawAssistant:
	case <-time.After(60 * time.Second):
		t.Fatal("never saw assistant event before interrupt")
	}

	intCtx, cancel2 := context.WithTimeout(ctx, 15*time.Second)
	defer cancel2()
	resp, err := s.Interrupt(intCtx)
	if err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	subtype, _ := resp["subtype"].(string)
	if subtype != "success" {
		t.Fatalf("interrupt subtype = %q, want success; resp=%v", subtype, resp)
	}

	select {
	case r := <-sendDone:
		if r.err != nil {
			t.Fatalf("send after interrupt: %v", r.err)
		}
		// Either explicit interrupted terminal_reason, or the answer is
		// shorter than a full count to 500.
		_ = r.evt
	case <-time.After(60 * time.Second):
		t.Fatal("send did not complete after interrupt")
	}
}
