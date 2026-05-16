// Package metrics records every completed turn into Prometheus counters
// plus an in-process per-session ledger (cost, tokens) the HTTP API
// exposes via /v1/sessions/{id}.
//
// One Record() call per turn — invoked from session.dispatch on every
// `result` event. The hot path is single-add to half a dozen counters;
// no allocation per call.
package metrics

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	reg = prometheus.NewRegistry()

	turnsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "claude_serve_turns_total",
			Help: "Completed turns by model and stop_reason.",
		},
		[]string{"model", "stop_reason"},
	)
	tokensTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "claude_serve_tokens_total",
			Help: "Tokens by model and kind (input, output, cache_read, cache_creation).",
		},
		[]string{"model", "kind"},
	)
	costTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "claude_serve_cost_usd_total",
			Help: "Cumulative US-dollar cost reported by claude, by model.",
		},
		[]string{"model"},
	)
	turnDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "claude_serve_turn_duration_seconds",
			Help:    "Wall time of a single turn, model end-to-end.",
			Buckets: prometheus.ExponentialBucketsRange(0.1, 120, 12),
		},
		[]string{"model"},
	)
	sessionsActive = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "claude_serve_sessions_active",
			Help: "Sessions currently held by the manager.",
		},
	)
	interruptsTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "claude_serve_interrupts_total",
			Help: "Interrupts (steerer-triggered or operator-triggered) issued.",
		},
	)
)

func init() {
	reg.MustRegister(turnsTotal, tokensTotal, costTotal, turnDuration, sessionsActive, interruptsTotal)
	reg.MustRegister(prometheus.NewGoCollector())
	reg.MustRegister(prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
}

// Turn captures what one completed turn contributed. All fields safe
// to leave zero — counters won't be touched for the absent ones.
type Turn struct {
	Model               string
	StopReason          string
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int
	CacheCreationTokens int
	CostUSD             float64
	Duration            time.Duration
}

// Record posts one turn's contribution to the global counters.
func Record(t Turn) {
	model := t.Model
	if model == "" {
		model = "unknown"
	}
	stop := t.StopReason
	if stop == "" {
		stop = "end_turn"
	}
	turnsTotal.WithLabelValues(model, stop).Inc()
	if t.InputTokens > 0 {
		tokensTotal.WithLabelValues(model, "input").Add(float64(t.InputTokens))
	}
	if t.OutputTokens > 0 {
		tokensTotal.WithLabelValues(model, "output").Add(float64(t.OutputTokens))
	}
	if t.CacheReadTokens > 0 {
		tokensTotal.WithLabelValues(model, "cache_read").Add(float64(t.CacheReadTokens))
	}
	if t.CacheCreationTokens > 0 {
		tokensTotal.WithLabelValues(model, "cache_creation").Add(float64(t.CacheCreationTokens))
	}
	if t.CostUSD > 0 {
		costTotal.WithLabelValues(model).Add(t.CostUSD)
	}
	if t.Duration > 0 {
		turnDuration.WithLabelValues(model).Observe(t.Duration.Seconds())
	}
}

// SessionsActiveSetter exposes the gauge for the session manager to
// keep in sync (Inc/Dec on Create/Close).
func SessionsActiveAdd(delta float64) { sessionsActive.Add(delta) }

// InterruptRecorded ticks the global interrupt counter.
func InterruptRecorded() { interruptsTotal.Inc() }

// Handler is the prom HTTP scrape endpoint. Mount at /metrics.
func Handler() http.Handler {
	return promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
}

// TurnFromResult extracts a Turn from a claude result event's Raw map.
// `duration_ms` from the event is used unless `override` is non-zero.
func TurnFromResult(model string, raw map[string]any, override time.Duration) Turn {
	t := Turn{Model: model, Duration: override}
	if t.Duration == 0 {
		if ms, ok := raw["duration_ms"].(float64); ok && ms > 0 {
			t.Duration = time.Duration(ms) * time.Millisecond
		}
	}
	if sr, ok := raw["stop_reason"].(string); ok {
		t.StopReason = sr
	}
	if usd, ok := raw["total_cost_usd"].(float64); ok {
		t.CostUSD = usd
	}
	usage, _ := raw["usage"].(map[string]any)
	t.InputTokens = intField(usage, "input_tokens")
	t.OutputTokens = intField(usage, "output_tokens")
	t.CacheReadTokens = intField(usage, "cache_read_input_tokens")
	t.CacheCreationTokens = intField(usage, "cache_creation_input_tokens")
	return t
}

func intField(m map[string]any, key string) int {
	if m == nil {
		return 0
	}
	if v, ok := m[key].(float64); ok {
		return int(v)
	}
	return 0
}
