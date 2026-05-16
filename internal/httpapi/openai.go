package httpapi

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/onvos/claude-serve/internal/claude"
	"github.com/onvos/claude-serve/internal/session"
	"github.com/onvos/claude-serve/internal/steer"
)

type openAIRequest struct {
	Model    string          `json:"model"`
	Messages []openAIMessage `json:"messages"`
	Stream   bool            `json:"stream"`
}

// openAIMessage accepts both content shapes the OpenAI Chat Completions
// API allows: a plain string, or an array of typed parts (currently we
// only extract `text` parts; image / audio parts are ignored).
type openAIMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

func (m openAIMessage) text() string { return contentToText(m.Content) }

func (s *Server) handleOpenAIChat(w http.ResponseWriter, r *http.Request) {
	var req openAIRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return
	}

	model := normalizeModel(req.Model)
	system := ""
	hist := make([]message, 0, len(req.Messages))
	for _, m := range req.Messages {
		text := m.text()
		if m.Role == "system" {
			if system == "" {
				system = text
			} else {
				system = system + "\n\n" + text
			}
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

	prompt := promptForTurn(isNew, system, hist)
	if prompt == "" {
		http.Error(w, "empty prompt", http.StatusBadRequest)
		return
	}

	completionID := "chatcmpl-" + uuid.NewString()
	created := time.Now().Unix()

	if req.Stream {
		s.streamOpenAI(w, r, sess, prompt, model, completionID, created, hist, convoKey)
		return
	}
	s.completeOpenAI(w, r, sess, prompt, model, completionID, created, hist, convoKey)
}

func (s *Server) streamOpenAI(
	w http.ResponseWriter, r *http.Request,
	sess *session.Session, prompt, model, id string, created int64,
	hist []message, convoKey string,
) {
	sse, err := newSSE(w)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	_ = sse.writeData(openAIStreamChunk(id, model, created, "assistant", "", ""))

	sentLen := 0
	finishReason := "stop"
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
		_ = sse.writeData(openAIStreamChunk(id, model, created, "", delta, ""))
	})
	if err != nil && clientCtx.Err() == nil {
		log.Printf("openai stream: %v (stderr=%s)", err, sess.Driver.Stderr())
	}
	if clientCtx.Err() != nil {
		return
	}
	_ = sse.writeData(openAIStreamChunk(id, model, created, "", "", finishReason))
	_ = sse.writeRaw("data: [DONE]\n\n")

	// Index the now-extended conversation under its post-turn hash so
	// the next request hits the same session and benefits from claude's
	// prompt cache.
	reply := assembled.String()
	if reply == "" {
		reply = resultText(result)
	}
	s.mgr.RegisterConvo(convoKeyAfter(hist, reply), sess.ID)
}

func (s *Server) completeOpenAI(
	w http.ResponseWriter, r *http.Request,
	sess *session.Session, prompt, model, id string, created int64,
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
	finish := stopReasonOpenAI(result)
	usage := buildOpenAIUsage(result)

	s.mgr.RegisterConvo(convoKeyAfter(hist, text), sess.ID)

	resp := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": text},
			"finish_reason": finish,
		}},
		"usage": usage,
	}
	w.Header().Set("content-type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func buildOpenAIUsage(result claude.Event) map[string]any {
	out := map[string]any{}
	u, ok := result.Raw["usage"].(map[string]any)
	if !ok {
		return out
	}
	if v, ok := u["input_tokens"].(float64); ok {
		out["prompt_tokens"] = int(v)
	}
	if v, ok := u["output_tokens"].(float64); ok {
		out["completion_tokens"] = int(v)
	}
	if p, pok := out["prompt_tokens"].(int); pok {
		if c, cok := out["completion_tokens"].(int); cok {
			out["total_tokens"] = p + c
		}
	}
	return out
}

func openAIStreamChunk(id, model string, created int64, role, content, finishReason string) map[string]any {
	delta := map[string]any{}
	if role != "" {
		delta["role"] = role
		delta["content"] = ""
	}
	if content != "" {
		delta["content"] = content
	}
	choice := map[string]any{
		"index":         0,
		"delta":         delta,
		"finish_reason": nil,
	}
	if finishReason != "" {
		choice["finish_reason"] = finishReason
		choice["delta"] = map[string]any{}
	}
	return map[string]any{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": created,
		"model":   model,
		"choices": []map[string]any{choice},
	}
}
