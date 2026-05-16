package httpapi

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/onvos/claude-serve/internal/claude"
	"github.com/onvos/claude-serve/internal/session"
	"github.com/onvos/claude-serve/internal/steer"
)

type anthropicRequest struct {
	Model    string             `json:"model"`
	System   string             `json:"system"`
	Messages []anthropicMessage `json:"messages"`
	Stream   bool               `json:"stream"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"` // string OR []ContentBlock
}

func (s *Server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request) {
	var req anthropicRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return
	}

	model := normalizeModel(req.Model)

	hist := make([]message, 0, len(req.Messages))
	for _, m := range req.Messages {
		text := contentToText(m.Content)
		if text == "" {
			continue
		}
		hist = append(hist, message{Role: m.Role, Content: text})
	}
	if len(hist) == 0 {
		http.Error(w, "no user message", http.StatusBadRequest)
		return
	}

	sess, isNew, convoKey, err := s.resolveSession(r.Context(), r, session.CreateOptions{Model: model}, hist)
	if err != nil {
		http.Error(w, fmt.Sprintf("session: %v", err), http.StatusInternalServerError)
		return
	}
	writeSessionHeader(w, sess.ID)

	prompt := promptForTurn(isNew, req.System, hist)
	if prompt == "" {
		http.Error(w, "empty prompt", http.StatusBadRequest)
		return
	}

	msgID := "msg_" + uuid.NewString()

	if req.Stream {
		s.streamAnthropic(w, r, sess, prompt, model, msgID, hist, convoKey)
		return
	}
	s.completeAnthropic(w, r, sess, prompt, model, msgID, hist, convoKey)
}

func (s *Server) streamAnthropic(
	w http.ResponseWriter, r *http.Request,
	sess *session.Session, prompt, model, msgID string,
	hist []message, convoKey string,
) {
	sse, err := newSSE(w)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	_ = sse.writeEvent("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            msgID,
			"type":          "message",
			"role":          "assistant",
			"content":       []any{},
			"model":         model,
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage":         map[string]any{"input_tokens": 0, "output_tokens": 0},
		},
	})
	_ = sse.writeEvent("content_block_start", map[string]any{
		"type":          "content_block_start",
		"index":         0,
		"content_block": map[string]any{"type": "text", "text": ""},
	})

	sentLen := 0
	var assembled strings.Builder
	clientCtx := r.Context()
	st := steer.New(sess, clientCtx)
	defer st.Stop()

	result, err := sess.Send(clientCtx, prompt, func(evt claude.Event) {
		if st.Done() {
			return
		}
		if evt.RawType != "assistant" {
			return
		}
		curr := extractAssistantText(evt)
		if len(curr) <= sentLen {
			return
		}
		delta := curr[sentLen:]
		sentLen = len(curr)
		assembled.WriteString(delta)
		_ = sse.writeEvent("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": 0,
			"delta": map[string]any{"type": "text_delta", "text": delta},
		})
	})
	if err != nil && clientCtx.Err() == nil {
		log.Printf("anthropic stream: %v (stderr=%s)", err, sess.Driver.Stderr())
	}
	if clientCtx.Err() != nil {
		return
	}

	_ = sse.writeEvent("content_block_stop", map[string]any{
		"type":  "content_block_stop",
		"index": 0,
	})

	stopReason := stopReasonAnthropic(result)
	usage := map[string]any{}
	if u, ok := result.Raw["usage"].(map[string]any); ok {
		usage = u
	}
	_ = sse.writeEvent("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stopReason, "stop_sequence": nil},
		"usage": usage,
	})
	_ = sse.writeEvent("message_stop", map[string]any{"type": "message_stop"})

	reply := assembled.String()
	if reply == "" {
		reply = resultText(result)
	}
	s.mgr.RegisterConvo(convoKeyAfter(hist, reply), sess.ID)
}

func (s *Server) completeAnthropic(
	w http.ResponseWriter, r *http.Request,
	sess *session.Session, prompt, model, msgID string,
	hist []message, convoKey string,
) {
	clientCtx := r.Context()
	st := steer.New(sess, clientCtx)
	defer st.Stop()

	result, err := sess.Send(clientCtx, prompt, nil)
	if err != nil {
		if clientCtx.Err() != nil {
			return
		}
		http.Error(w, fmt.Sprintf("send: %v (stderr=%s)", err, sess.Driver.Stderr()), http.StatusBadGateway)
		return
	}

	text := resultText(result)
	stopReason := stopReasonAnthropic(result)
	usage := map[string]any{}
	if u, ok := result.Raw["usage"].(map[string]any); ok {
		usage = u
	}

	s.mgr.RegisterConvo(convoKeyAfter(hist, text), sess.ID)

	resp := map[string]any{
		"id":            msgID,
		"type":          "message",
		"role":          "assistant",
		"model":         model,
		"content":       []map[string]any{{"type": "text", "text": text}},
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage":         usage,
	}
	w.Header().Set("content-type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func contentToText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var b []byte
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if t, _ := m["type"].(string); t == "text" {
				if s, ok := m["text"].(string); ok {
					b = append(b, s...)
				}
			}
		}
		return string(b)
	}
	return ""
}
