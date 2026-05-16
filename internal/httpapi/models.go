package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

var supportedModels = []string{"sonnet", "opus", "haiku"}

// handleModels serves GET /v1/models with the three claude families we
// expose. Both OpenAI and Anthropic clients accept this shape.
func (s *Server) handleModels(w http.ResponseWriter, _ *http.Request) {
	now := time.Now().Unix()
	data := make([]map[string]any, len(supportedModels))
	for i, m := range supportedModels {
		data[i] = map[string]any{
			"id":       m,
			"object":   "model",
			"created":  now,
			"owned_by": "claude-serve",
		}
	}
	w.Header().Set("content-type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
}

// normalizeModel maps a client-supplied model name to claude's canonical
// family. Accepts bare names ("haiku"), versioned IDs
// ("claude-3-5-sonnet-…", "claude-sonnet-4-…"), and anything else by
// falling back to sonnet.
func normalizeModel(in string) string {
	low := strings.ToLower(in)
	for _, m := range supportedModels {
		if strings.Contains(low, m) {
			return m
		}
	}
	return "sonnet"
}
