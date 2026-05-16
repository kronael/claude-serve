// Package steer watches a caller's context. When the caller goes away
// mid-turn (HTTP disconnect, MCP cancellation), the steerer fires exactly
// one Interrupt on the underlying session.
//
// Independent of incoming events — so even a silent (computing/blocked)
// claude still gets interrupted promptly when the caller gives up.
package steer

import (
	"context"
	"sync/atomic"
	"time"
)

// Interruptible is the subset of *session.Session the steerer needs.
// Lives here to avoid an import cycle with internal/session.
type Interruptible interface {
	Interrupt(ctx context.Context) (map[string]any, error)
}

// Steerer watches callerCtx for cancellation and fires one Interrupt.
type Steerer struct {
	fired    atomic.Bool
	cancel   context.CancelFunc
	watchEnd chan struct{}
}

// New installs a steerer for the given session, watching callerCtx.
// Call Stop() when the turn completes normally to cancel the watcher.
func New(sess Interruptible, callerCtx context.Context) *Steerer {
	ctx, cancel := context.WithCancel(callerCtx)
	s := &Steerer{
		cancel:   cancel,
		watchEnd: make(chan struct{}),
	}
	go func() {
		defer close(s.watchEnd)
		<-ctx.Done()
		if callerCtx.Err() == nil {
			return // we stopped naturally (turn completed)
		}
		if s.fired.CompareAndSwap(false, true) {
			ictx, icancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer icancel()
			_, _ = sess.Interrupt(ictx)
		}
	}()
	return s
}

// Done reports whether the steerer has fired Interrupt. Callbacks that
// stream incremental output should check this and skip — once we've
// interrupted, further deltas are noise.
func (s *Steerer) Done() bool { return s.fired.Load() }

// Stop cancels the watcher when the turn completes normally. Blocks
// until the watcher has exited so no Interrupt fires after we return.
func (s *Steerer) Stop() {
	s.cancel()
	<-s.watchEnd
}
