package httpapi

import (
	"context"
	"net/http"

	"github.com/onvos/claude-serve/internal/session"
)

// resolveSession looks up an existing session by X-Session-Id header (or
// the `session_id` query parameter, equivalent fallback). If none is set,
// or the named session doesn't exist, a new one is created with the given
// options. When `id` was supplied but unknown, the new session is created
// with that ID — meaning the client gets back the ID they asked for, and
// the next call with the same ID will hit the now-existing session.
//
// Returns (session, isNew). isNew=true means the caller should seed the
// session with full history; false means only the latest user message
// should be sent (the session already has the prior context).
func (s *Server) resolveSession(
	ctx context.Context, r *http.Request, opts session.CreateOptions,
) (*session.Session, bool, error) {
	id := r.Header.Get("X-Session-Id")
	if id == "" {
		id = r.URL.Query().Get("session_id")
	}

	if id != "" {
		if sess, ok := s.mgr.Get(id); ok {
			return sess, false, nil
		}
		opts.SessionID = id
	}
	if opts.Cwd == "" {
		opts.Cwd = s.defaultCwd
	}

	sess, err := s.mgr.Create(ctx, opts)
	return sess, true, err
}

// writeSessionHeader stamps the session ID onto the response so clients
// that don't yet know the ID can capture it and pass it back on the
// next request.
func writeSessionHeader(w http.ResponseWriter, id string) {
	if id == "" {
		return
	}
	w.Header().Set("X-Session-Id", id)
}

// promptForTurn decides what to send to claude for one turn. If isNew is
// true the full flattened history is the prompt; otherwise only the last
// user message (claude already has the prior context in its session).
func promptForTurn(isNew bool, system string, hist []message) string {
	if isNew {
		_, prompt := flattenMessages(system, hist)
		return prompt
	}
	if len(hist) == 0 {
		return ""
	}
	last := hist[len(hist)-1]
	return last.Content
}
