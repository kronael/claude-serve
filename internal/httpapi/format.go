package httpapi

import (
	"fmt"
	"strings"

	"github.com/onvos/claude-serve/internal/claude"
)

// message is one normalized chat-history entry.
type message struct {
	Role    string
	Content string
}

// flattenMessages builds a single prompt string that seeds a fresh claude
// session with prior conversation history. Used for stateless requests
// and for the very first turn of a named session that didn't exist yet.
// Prior turns are framed as a labeled transcript; the latest user
// message is appended as the focus.
//
// Returns (system, prompt). Either may be empty.
func flattenMessages(system string, messages []message) (string, string) {
	system = strings.TrimSpace(system)
	if len(messages) == 0 {
		return system, ""
	}
	last := strings.TrimSpace(messages[len(messages)-1].Content)
	prior := messages[:len(messages)-1]

	if len(prior) == 0 {
		return system, last
	}

	var b strings.Builder
	b.WriteString("Conversation so far:\n\n")
	for _, m := range prior {
		role := m.Role
		if role == "" {
			role = "user"
		}
		fmt.Fprintf(&b, "[%s]: %s\n\n", role, strings.TrimSpace(m.Content))
	}
	b.WriteString("Now respond to this new message from the user:\n\n")
	b.WriteString(last)
	return system, b.String()
}

// extractAssistantText pulls just the assistant-visible text from an
// `assistant` event (skips `thinking` content blocks). claude emits one
// event per content block as it completes; this returns the cumulative
// text-content-only of the message at the time of the event.
func extractAssistantText(evt claude.Event) string {
	msg, _ := evt.Raw["message"].(map[string]any)
	if msg == nil {
		return ""
	}
	content, _ := msg["content"].([]any)
	var b strings.Builder
	for _, item := range content {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := m["type"].(string); t == "text" {
			if s, ok := m["text"].(string); ok {
				b.WriteString(s)
			}
		}
	}
	return b.String()
}

// resultText pulls the final text from a `result` event, with extractor
// fallbacks if `result` field is missing.
func resultText(evt claude.Event) string {
	if s, ok := evt.Raw["result"].(string); ok {
		return s
	}
	return claude.ExtractText(evt)
}

// stopReasonOpenAI maps claude's stop_reason to OpenAI's finish_reason.
// Unknown reasons fall through to "stop" (the OpenAI default).
func stopReasonOpenAI(evt claude.Event) string {
	sr, _ := evt.Raw["stop_reason"].(string)
	switch sr {
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	}
	return "stop"
}

// stopReasonAnthropic returns the value the Anthropic Messages API uses
// in the `message_delta.delta.stop_reason` field.
func stopReasonAnthropic(evt claude.Event) string {
	if tr, ok := evt.Raw["terminal_reason"].(string); ok && tr == "interrupted" {
		return "end_turn"
	}
	if sr, ok := evt.Raw["stop_reason"].(string); ok && sr != "" {
		return sr
	}
	return "end_turn"
}
