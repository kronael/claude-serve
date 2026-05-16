package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/onvos/claude-serve/internal/session"
)

// GET  /v1/sessions          → list active sessions (id, turns, usage, last_used)
// GET  /v1/sessions/{id}     → one session's metadata + cumulative usage
// DELETE /v1/sessions/{id}   → terminate one session
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/sessions")
	path = strings.TrimPrefix(path, "/")

	switch {
	case path == "" && r.Method == http.MethodGet:
		s.listSessions(w, r)
	case path != "" && r.Method == http.MethodGet:
		s.getSession(w, r, path)
	case path != "" && r.Method == http.MethodDelete:
		s.deleteSession(w, r, path)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) listSessions(w http.ResponseWriter, _ *http.Request) {
	ids := s.mgr.List()
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		sess, ok := s.mgr.Get(id)
		if !ok {
			continue
		}
		out = append(out, sessionPayload(id, sess))
	}
	w.Header().Set("content-type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": out})
}

func (s *Server) getSession(w http.ResponseWriter, _ *http.Request, id string) {
	sess, ok := s.mgr.Get(id)
	if !ok {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	w.Header().Set("content-type", "application/json")
	_ = json.NewEncoder(w).Encode(sessionPayload(id, sess))
}

func (s *Server) deleteSession(w http.ResponseWriter, _ *http.Request, id string) {
	if err := s.mgr.Close(id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("content-type", "application/json")
	_, _ = w.Write([]byte(`{"deleted":true}`))
}

func sessionPayload(id string, sess *session.Session) map[string]any {
	return map[string]any{
		"id":        id,
		"turns":     sess.Turns(),
		"last_used": sess.LastUsed().UTC().Format(time.RFC3339),
		"usage":     sess.Usage(),
	}
}
