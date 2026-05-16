// Package session owns the lifecycle of named claude subprocesses.
// One session = one Driver + a goroutine that pushes Events to interested readers.
package session

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/onvos/claude-serve/internal/claude"
	"github.com/onvos/claude-serve/internal/metrics"
)

// Session wraps a claude.Driver with a stable ID and a pluggable event sink.
//
// Concurrency model:
//
//   - sendMu serializes the *setup* phase of Send (sink registration +
//     stdin write). It is released before Send blocks on the result, so a
//     queued Send is not stalled by another Send waiting for its result
//     or by another Send's post-cancel grace path.
//   - sinkMu guards `sink` plus `orphanedResults`. Both are read/written
//     by dispatch on every event.
//   - usedMu guards lastUsed / turns / inFlight.
//
// Trailing-result correctness:
//
//	When a Send returns early (ctx fired), the in-flight turn is still
//	running inside claude. Its eventual `result` event arrives later.
//	Send increments `orphanedResults` on early-return; dispatch consumes
//	one of those on the next `result` event, counts the turn, and does
//	NOT forward it to the (possibly new) installed sink. This keeps the
//	turn counter accurate AND prevents the trailing result from being
//	delivered to the next Send's caller.
type Session struct {
	ID     string
	Driver *claude.Driver

	sendMu sync.Mutex // serializes Send setup (sink install + stdin write)

	sinkMu          sync.Mutex
	sink            func(claude.Event)
	orphanedResults int // # of `result` events to swallow + count, not forward

	usedMu   sync.Mutex
	lastUsed time.Time
	turns    int
	inFlight int

	// Per-session accumulation of what claude billed us for each turn.
	// Exposed via the HTTP API for operator visibility; also fed to the
	// global Prometheus counters by the dispatch loop.
	totalCostUSD             float64
	totalInputTokens         int
	totalOutputTokens        int
	totalCacheReadTokens     int
	totalCacheCreationTokens int
	model                    string // set on Create; sticky for billing labels

	closed chan struct{}
}

// Usage is the per-session billing snapshot.
type Usage struct {
	Turns                int     `json:"turns"`
	CostUSD              float64 `json:"cost_usd"`
	InputTokens          int     `json:"input_tokens"`
	OutputTokens         int     `json:"output_tokens"`
	CacheReadTokens      int     `json:"cache_read_input_tokens"`
	CacheCreationTokens  int     `json:"cache_creation_input_tokens"`
}

// Usage returns the cumulative billing snapshot for this session.
func (s *Session) Usage() Usage {
	s.usedMu.Lock()
	defer s.usedMu.Unlock()
	return Usage{
		Turns:               s.turns,
		CostUSD:             s.totalCostUSD,
		InputTokens:         s.totalInputTokens,
		OutputTokens:        s.totalOutputTokens,
		CacheReadTokens:     s.totalCacheReadTokens,
		CacheCreationTokens: s.totalCacheCreationTokens,
	}
}

// CreateOptions is the user-facing knobs for spawning a session.
type CreateOptions struct {
	Model          string
	Cwd            string
	SessionID      string // if "", a new UUID is generated
	Resume         string
	MCPConfig      string
	PermissionMode string
	AddDirs        []string
	Env            []string
}

// Manager holds active sessions plus a conversation-key → session-id
// index for auto-cache (clients that re-send full history each turn,
// like pi and hermes, can hit the same claude subprocess across turns
// without setting X-Session-Id).
type Manager struct {
	mu        sync.Mutex
	sessions  map[string]*Session
	convoKeys map[string]string // conversation-history hash → session id
	sweepCxl  context.CancelFunc
}

func NewManager() *Manager {
	return &Manager{
		sessions:  map[string]*Session{},
		convoKeys: map[string]string{},
	}
}

// RegisterConvo associates a conversation-history hash with a session
// id. Called after each completed turn so the *next* turn's hash —
// computed by the caller from the client's full history — can resolve
// back to the same session.
func (m *Manager) RegisterConvo(key, sessionID string) {
	if key == "" || sessionID == "" {
		return
	}
	m.mu.Lock()
	m.convoKeys[key] = sessionID
	m.mu.Unlock()
}

// LookupConvo returns the session id (if any) for a conversation key.
// Garbage entries — keys pointing to a session that's been closed —
// are pruned on lookup.
func (m *Manager) LookupConvo(key string) (string, bool) {
	if key == "" {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.convoKeys[key]
	if !ok {
		return "", false
	}
	if _, alive := m.sessions[id]; !alive {
		delete(m.convoKeys, key)
		return "", false
	}
	return id, true
}

// Create spawns a new session.
func (m *Manager) Create(ctx context.Context, opts CreateOptions) (*Session, error) {
	id := opts.SessionID
	if id == "" {
		id = uuid.NewString()
	}
	m.mu.Lock()
	if _, exists := m.sessions[id]; exists {
		m.mu.Unlock()
		return nil, fmt.Errorf("session %s already exists", id)
	}
	m.mu.Unlock()

	cfg := claude.Config{
		Model:          opts.Model,
		Cwd:            opts.Cwd,
		SessionID:      id,
		Resume:         opts.Resume,
		MCPConfig:      opts.MCPConfig,
		PermissionMode: opts.PermissionMode,
		AddDirs:        opts.AddDirs,
		Env:            opts.Env,
	}
	drv, err := claude.Spawn(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s := &Session{
		ID:       id,
		Driver:   drv,
		model:    opts.Model,
		closed:   make(chan struct{}),
		lastUsed: time.Now(),
	}
	go s.dispatch()
	metrics.SessionsActiveAdd(1)

	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	return s, nil
}

// Get returns a session by ID.
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	return s, ok
}

// List returns all active session IDs.
func (m *Manager) List() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		out = append(out, id)
	}
	return out
}

// Close terminates a session by ID and removes it from the manager.
// Waits briefly for in-flight Sends to drain so manual DELETE doesn't
// yank stdin from underneath a live request; forces close after grace.
func (m *Manager) Close(id string) error {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("session %s not found", id)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && s.InFlight() > 0 {
		time.Sleep(20 * time.Millisecond)
	}
	return s.Close()
}

// CloseAll terminates every active session and stops the idle sweeper.
func (m *Manager) CloseAll() {
	if m.sweepCxl != nil {
		m.sweepCxl()
	}
	m.mu.Lock()
	ss := make([]*Session, 0, len(m.sessions))
	for id, s := range m.sessions {
		ss = append(ss, s)
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	for _, s := range ss {
		_ = s.Close()
	}
}

// StartIdleSweep closes sessions that have been idle for at least
// idleTimeout. Runs until the manager is closed.
func (m *Manager) StartIdleSweep(idleTimeout, interval time.Duration) {
	if idleTimeout <= 0 || interval <= 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.sweepCxl = cancel
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.sweepIdle(idleTimeout)
			}
		}
	}()
}

func (m *Manager) sweepIdle(idleTimeout time.Duration) {
	cutoff := time.Now().Add(-idleTimeout)
	m.mu.Lock()
	var victims []*Session
	for id, s := range m.sessions {
		// Never reap a session with an in-flight Send: the caller
		// holds a pointer and a Close here would race the next stdin
		// write into a closed pipe → 502 to the user.
		if s.InFlight() > 0 {
			continue
		}
		if s.LastUsed().Before(cutoff) {
			victims = append(victims, s)
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()
	for _, s := range victims {
		_ = s.Close()
	}
}

// LastUsed returns the last-used timestamp.
func (s *Session) LastUsed() time.Time {
	s.usedMu.Lock()
	defer s.usedMu.Unlock()
	return s.lastUsed
}

// Turns returns the number of completed turns.
func (s *Session) Turns() int {
	s.usedMu.Lock()
	defer s.usedMu.Unlock()
	return s.turns
}

// InFlight returns the count of Send calls currently active.
func (s *Session) InFlight() int {
	s.usedMu.Lock()
	defer s.usedMu.Unlock()
	return s.inFlight
}

func (s *Session) bumpTurn() {
	s.usedMu.Lock()
	s.turns++
	s.lastUsed = time.Now()
	s.usedMu.Unlock()
}

func (s *Session) incInFlight() {
	s.usedMu.Lock()
	s.inFlight++
	s.lastUsed = time.Now()
	s.usedMu.Unlock()
}

func (s *Session) decInFlight() {
	s.usedMu.Lock()
	s.inFlight--
	s.usedMu.Unlock()
}

// dispatch fans the driver's events to the current sink. Orphaned trailing
// `result` events (from a Send that gave up early) are counted and swallowed
// here so they never leak into the next Send's callback. Every observed
// `result` — sink or orphan — is billed via metrics.Record and added to
// the per-session usage totals.
func (s *Session) dispatch() {
	defer close(s.closed)
	for evt := range s.Driver.Events() {
		s.sinkMu.Lock()
		if evt.RawType == "result" && s.orphanedResults > 0 {
			s.orphanedResults--
			s.sinkMu.Unlock()
			s.bumpTurn()
			s.recordTurn(evt)
			continue
		}
		sink := s.sink
		s.sinkMu.Unlock()
		if sink != nil {
			sink(evt)
		}
		if evt.RawType == "result" && sink != nil {
			s.recordTurn(evt)
		}
	}
}

// recordTurn updates per-session totals and emits the global metrics
// counters for one completed turn.
func (s *Session) recordTurn(evt claude.Event) {
	t := metrics.TurnFromResult(s.model, evt.Raw, 0)
	metrics.Record(t)

	s.usedMu.Lock()
	s.totalCostUSD += t.CostUSD
	s.totalInputTokens += t.InputTokens
	s.totalOutputTokens += t.OutputTokens
	s.totalCacheReadTokens += t.CacheReadTokens
	s.totalCacheCreationTokens += t.CacheCreationTokens
	s.usedMu.Unlock()
}

// Send writes a user message and streams events to onEvent until the matching
// result event arrives. Returns the result event.
//
// sendMu is held across normal-path wait-for-result so concurrent Sends on
// the same session queue (claude processes one turn at a time). On caller
// ctx cancellation, sendMu is released IMMEDIATELY so queued Sends can
// proceed; the trailing result of the abandoned turn is counted by
// dispatch (via orphanedResults) and not delivered to whatever sink the
// next Send installs.
func (s *Session) Send(ctx context.Context, text string, onEvent func(claude.Event)) (claude.Event, error) {
	s.incInFlight()
	defer s.decInFlight()

	resultCh := make(chan claude.Event, 1)
	sink := func(evt claude.Event) {
		if onEvent != nil {
			onEvent(evt)
		}
		if evt.RawType == "result" {
			s.bumpTurn()
			select {
			case resultCh <- evt:
			default:
			}
		}
	}

	s.sendMu.Lock()
	s.setSink(sink)
	if err := s.Driver.SendUserMessage(text); err != nil {
		s.setSink(nil)
		s.sendMu.Unlock()
		return claude.Event{}, err
	}

	select {
	case evt := <-resultCh:
		s.setSink(nil)
		s.sendMu.Unlock()
		return evt, nil

	case <-ctx.Done():
		// Caller gave up. Release sendMu immediately so a queued Send
		// can proceed. Orphan one trailing result so dispatch counts
		// the turn we abandoned and doesn't deliver it to the next
		// Send's sink.
		s.sinkMu.Lock()
		select {
		case evt := <-resultCh:
			// Result raced in just before we took sinkMu.
			s.sink = nil
			s.sinkMu.Unlock()
			s.sendMu.Unlock()
			return evt, nil
		default:
		}
		s.sink = nil
		s.orphanedResults++
		s.sinkMu.Unlock()
		s.sendMu.Unlock()
		return claude.Event{}, ctx.Err()

	case <-s.closed:
		s.sendMu.Unlock()
		return claude.Event{}, errors.New("session closed mid-turn")
	}
}

func (s *Session) setSink(sink func(claude.Event)) {
	s.sinkMu.Lock()
	s.sink = sink
	s.sinkMu.Unlock()
}

// Interrupt forwards a control_request{interrupt} to the underlying claude
// process and waits for its control_response.
func (s *Session) Interrupt(ctx context.Context) (map[string]any, error) {
	metrics.InterruptRecorded()
	return s.Driver.Interrupt(ctx)
}

// Close terminates the underlying subprocess and waits for dispatch to drain.
func (s *Session) Close() error {
	err := s.Driver.Close()
	<-s.closed
	metrics.SessionsActiveAdd(-1)
	return err
}
