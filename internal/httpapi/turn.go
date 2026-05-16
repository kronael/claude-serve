package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/onvos/claude-serve/internal/session"
)

// resolveSession picks the right claude session for an incoming request,
// in this precedence order:
//
//  1. Explicit `X-Session-Id` header (or `session_id` query parameter).
//     Always wins; lets callers manage sessions deliberately.
//  2. Auto-cache: hash of the prior conversation history (everything
//     except the latest user message). Lets stateless clients like pi
//     and hermes reuse the same claude subprocess across turns without
//     setting any header.
//  3. New session — caller is starting a fresh conversation.
//
// Returns (session, isNew). `isNew=true` means the caller should send
// the full flattened history; `false` means only the latest user
// message should be sent — claude already has the prior context.
func (s *Server) resolveSession(
	ctx context.Context, r *http.Request,
	opts session.CreateOptions, hist []message,
) (sess *session.Session, isNew bool, convoKey string, err error) {
	// (1) explicit header / query
	if id := r.Header.Get("X-Session-Id"); id != "" {
		if existing, ok := s.mgr.Get(id); ok {
			return existing, false, convoKeyFor(hist), nil
		}
		opts.SessionID = id
	} else if id := r.URL.Query().Get("session_id"); id != "" {
		if existing, ok := s.mgr.Get(id); ok {
			return existing, false, convoKeyFor(hist), nil
		}
		opts.SessionID = id
	}

	// (2) auto-cache by conversation-history hash
	convoKey = convoKeyFor(hist)
	if id, ok := s.mgr.LookupConvo(convoKey); ok {
		if existing, ok := s.mgr.Get(id); ok {
			return existing, false, convoKey, nil
		}
	}

	// (3) new session
	if opts.Cwd == "" {
		opts.Cwd = s.defaultCwd
	}
	sess, err = s.mgr.Create(ctx, opts)
	return sess, true, convoKey, err
}

// convoKeyFor hashes the conversation history *up to but not including*
// the latest user message. That's the "what claude already knows about
// this conversation" fingerprint. Used as the auto-cache lookup key.
func convoKeyFor(hist []message) string {
	if len(hist) <= 1 {
		// Single-message request: no prior context — every new
		// conversation hashes the same and would collide. Use a
		// unique-per-call key (we won't find a match → new session).
		return ""
	}
	return hashHistory(hist[:len(hist)-1])
}

// convoKeyAfter hashes the history *including* the assistant's reply
// to the latest user message. Registered after the turn completes so
// the next request — which will carry this assistant reply as part of
// its prior history — finds the same session.
func convoKeyAfter(hist []message, assistantReply string) string {
	withReply := make([]message, 0, len(hist)+1)
	withReply = append(withReply, hist...)
	withReply = append(withReply, message{Role: "assistant", Content: assistantReply})
	return hashHistory(withReply)
}

func hashHistory(hist []message) string {
	h := sha256.New()
	for _, m := range hist {
		h.Write([]byte(m.Role))
		h.Write([]byte{0})
		h.Write([]byte(strings.TrimSpace(m.Content)))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// writeSessionHeader stamps the session id on the response so clients
// that want explicit control can capture and reuse it on later calls.
func writeSessionHeader(w http.ResponseWriter, id string) {
	if id != "" {
		w.Header().Set("X-Session-Id", id)
	}
}

// promptForTurn picks what to send to claude. New session → full
// flattened history as the seed. Reused session → only the latest
// user message (claude already has the prior context).
func promptForTurn(isNew bool, system string, hist []message) string {
	if isNew {
		_, prompt := flattenMessages(system, hist)
		return prompt
	}
	if len(hist) == 0 {
		return ""
	}
	return hist[len(hist)-1].Content
}
