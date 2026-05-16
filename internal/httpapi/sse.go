package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// sseWriter wraps an http.ResponseWriter with the SSE bookkeeping both
// API families share: required headers, per-event framing, explicit flush.
type sseWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
}

func newSSE(w http.ResponseWriter) (*sseWriter, error) {
	f, ok := w.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("response writer does not support flushing")
	}
	w.Header().Set("content-type", "text/event-stream")
	w.Header().Set("cache-control", "no-cache, no-transform")
	w.Header().Set("connection", "keep-alive")
	w.Header().Set("x-accel-buffering", "no") // disable nginx buffering when fronted
	w.WriteHeader(http.StatusOK)
	f.Flush()
	return &sseWriter{w: w, flusher: f}, nil
}

// writeData emits a default-event message (OpenAI shape: `data: {...}`).
func (s *sseWriter) writeData(payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(s.w, "data: %s\n\n", b); err != nil {
		return err
	}
	s.flusher.Flush()
	return nil
}

// writeEvent emits a named event (Anthropic shape: `event: X\ndata: {...}`).
func (s *sseWriter) writeEvent(name string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, b); err != nil {
		return err
	}
	s.flusher.Flush()
	return nil
}

// writeRaw emits a literal SSE field (used for the `data: [DONE]` terminator).
func (s *sseWriter) writeRaw(line string) error {
	if _, err := fmt.Fprint(s.w, line); err != nil {
		return err
	}
	s.flusher.Flush()
	return nil
}
