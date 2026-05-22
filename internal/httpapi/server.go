// Package httpapi exposes the session manager as OpenAI- and
// Anthropic-compatible HTTP APIs over SSE. Mid-stream client disconnect
// triggers Driver.Interrupt — that's the steering hook.
package httpapi

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/onvos/claude-serve/internal/metrics"
	"github.com/onvos/claude-serve/internal/session"
)

type Server struct {
	mgr        *session.Manager
	mux        *http.ServeMux
	srv        *http.Server
	verbose    bool
	defaultCwd string
	apiKey     string
}

// SetDefaultCwd configures the working directory that newly-spawned claude
// sessions inherit. Empty (the default) inherits the parent process cwd.
func (s *Server) SetDefaultCwd(dir string) { s.defaultCwd = dir }

func New(mgr *session.Manager, addr string, verbose bool, apiKey string) *Server {
	s := &Server{mgr: mgr, mux: http.NewServeMux(), verbose: verbose, apiKey: apiKey}
	s.routes()
	s.srv = &http.Server{
		Addr:              addr,
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      0, // streaming responses need an unbounded write window
		IdleTimeout:       120 * time.Second,
	}
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", s.handleHealth)
	s.mux.HandleFunc("GET /v1/models", s.handleModels)
	s.mux.HandleFunc("POST /v1/chat/completions", s.handleOpenAIChat)
	s.mux.HandleFunc("POST /v1/messages", s.handleAnthropicMessages)
	s.mux.HandleFunc("/v1/sessions/", s.handleSessions)
	s.mux.HandleFunc("/v1/sessions", s.handleSessions)
	s.mux.Handle("GET /metrics", metrics.Handler())
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.verbose {
		log.Printf("http %s %s", r.Method, r.URL.Path)
	}
	if s.apiKey != "" && r.URL.Path != "/health" {
		// RFC 7235: auth scheme is case-insensitive; token is not.
		auth := r.Header.Get("Authorization")
		token, ok := strings.CutPrefix(strings.ToLower(auth), "bearer ")
		if !ok || auth[len(auth)-len(token):] != s.apiKey {
			w.Header().Set("content-type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key","type":"authentication_error"}}`))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) ListenAndServe() error { return s.srv.ListenAndServe() }
func (s *Server) Shutdown(ctx context.Context) error {
	return s.srv.Shutdown(ctx)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("content-type", "application/json")
	w.Write([]byte(`{"status":"ok"}`))
}
