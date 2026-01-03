package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/swaggest/swgui/v5emb"
)

type Server struct {
	cfg     *Config
	claude  *ClaudeRunner
	mux     *http.ServeMux
	handler http.Handler
}

func NewServer(cfg *Config, claude *ClaudeRunner) *Server {
	s := &Server{
		cfg:    cfg,
		claude: claude,
		mux:    http.NewServeMux(),
	}
	s.routes()
	s.handler = CORSMiddleware(cfg, AuthMiddleware(cfg.JWTSecret, s.mux))
	return s
}

func CORSMiddleware(cfg *Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}

		// In dev mode (no auth), allow all origins
		// In production, allow same-host origins
		allowed := cfg.JWTSecret == "" || strings.Contains(origin, r.Host)
		if allowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}

		// Handle preflight
		if r.Method == "OPTIONS" {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) Addr() string {
	return s.cfg.Address
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) routes() {
	// Ollama API
	s.mux.HandleFunc("POST /api/chat", s.handleChat)
	s.mux.HandleFunc("POST /api/generate", s.handleGenerate)
	s.mux.HandleFunc("GET /api/tags", s.handleTags)
	s.mux.HandleFunc("GET /api/version", s.handleVersion)

	// OpenAI API
	s.mux.HandleFunc("POST /v1/chat/completions", s.handleV1Chat)
	s.mux.HandleFunc("GET /v1/models", s.handleV1Models)

	// Claude Code API
	s.mux.HandleFunc("GET /v1/sessions", s.handleSessions)
	s.mux.HandleFunc("GET /v1/claude-stream", s.handleWSStream)
	s.mux.HandleFunc("GET /v1/shell", s.handleShell)

	// Health
	s.mux.HandleFunc("GET /health", s.handleHealth)

	// Docs
	s.mux.HandleFunc("GET /openapi.json", s.handleOpenAPI)
	s.mux.Handle("GET /docs/", v5emb.New("claude-serve", "/openapi.json", "/docs/"))
	s.mux.HandleFunc("GET /docs", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/docs/", http.StatusMovedPermanently)
	})
}

// ToolOptions are Claude CLI tool configuration options.
// Embedded in request types to avoid duplication.
type ToolOptions struct {
	RawOutput       bool   `json:"raw_output,omitempty"`
	Tools           string `json:"tools,omitempty"`
	AllowedTools    string `json:"allowed_tools,omitempty"`
	DisallowedTools string `json:"disallowed_tools,omitempty"`
	PermissionMode  string `json:"permission_mode,omitempty"`
}

type ChatRequest struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Stream   *bool     `json:"stream"`
	ToolOptions
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ChatResponse struct {
	Model     string    `json:"model"`
	CreatedAt time.Time `json:"created_at"`
	Message   Message   `json:"message"`
	Done      bool      `json:"done"`
}

type GenerateRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Stream *bool  `json:"stream"`
	ToolOptions
}

type GenerateResponse struct {
	Model     string    `json:"model"`
	CreatedAt time.Time `json:"created_at"`
	Response  string    `json:"response"`
	Done      bool      `json:"done"`
}

type TagsResponse struct {
	Models []ModelInfo `json:"models"`
}

type ModelInfo struct {
	Name       string    `json:"name"`
	ModifiedAt time.Time `json:"modified_at"`
	Size       int64     `json:"size"`
}

type VersionResponse struct {
	Version string `json:"version"`
}

type ErrorResponse struct {
	Error string `json:"error"`
}

// OpenAI API types

type V1ChatRequest struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Stream   *bool     `json:"stream"`
	ToolOptions
}

type V1ChatResponse struct {
	ID      string     `json:"id"`
	Object  string     `json:"object"`
	Created int64      `json:"created"`
	Model   string     `json:"model"`
	Choices []V1Choice `json:"choices"`
	Usage   *V1Usage   `json:"usage,omitempty"`
}

type V1Choice struct {
	Index        int      `json:"index"`
	Message      *Message `json:"message,omitempty"`
	Delta        *V1Delta `json:"delta,omitempty"`
	FinishReason *string  `json:"finish_reason"`
}

type V1Delta struct {
	Role    string `json:"role,omitempty"`
	Content string `json:"content,omitempty"`
}

type V1Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type V1ModelsResponse struct {
	Object string        `json:"object"`
	Data   []V1ModelInfo `json:"data"`
}

type V1ModelInfo struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

type V1ErrorResponse struct {
	Error V1Error `json:"error"`
}

type V1Error struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    string `json:"code"`
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	var req ChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}

	if len(req.Messages) == 0 {
		s.writeError(w, http.StatusBadRequest, "messages required")
		return
	}

	prompt := s.buildPrompt(req.Messages)
	opts := s.buildRunOptions(req.ToolOptions)

	stream := true
	if req.Stream != nil {
		stream = *req.Stream
	}

	ctx := r.Context()
	if req.RawOutput {
		s.streamRaw(ctx, w, prompt, opts)
	} else if stream {
		s.streamChat(ctx, w, req.Model, prompt, opts)
	} else {
		s.syncChat(ctx, w, req.Model, prompt, opts)
	}
}

func (s *Server) buildRunOptions(t ToolOptions) *RunOptions {
	if t.Tools == "" && t.AllowedTools == "" && t.DisallowedTools == "" && t.PermissionMode == "" {
		return nil
	}
	return &RunOptions{
		Tools:           t.Tools,
		AllowedTools:    t.AllowedTools,
		DisallowedTools: t.DisallowedTools,
		PermissionMode:  t.PermissionMode,
	}
}

func (s *Server) buildPrompt(messages []Message) string {
	var sb strings.Builder
	for _, m := range messages {
		if m.Role == "system" {
			sb.WriteString("[System]: ")
		} else if m.Role == "assistant" {
			sb.WriteString("[Assistant]: ")
		} else {
			sb.WriteString("[User]: ")
		}
		sb.WriteString(m.Content)
		sb.WriteString("\n\n")
	}
	return sb.String()
}

func (s *Server) streamRaw(ctx context.Context, w http.ResponseWriter, prompt string, opts *RunOptions) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, "streaming not supported")
		return
	}

	reader, err := s.claude.StreamJSON(ctx, prompt, opts)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer reader.Close()

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Transfer-Encoding", "chunked")

	buf := make([]byte, 4096)
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			w.Write(buf[:n])
			flusher.Flush()
		}
		if err != nil {
			break
		}
	}
}

func (s *Server) streamChat(ctx context.Context, w http.ResponseWriter, model, prompt string, opts *RunOptions) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, "streaming not supported")
		return
	}

	reader, err := s.claude.Stream(ctx, prompt, opts)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Transfer-Encoding", "chunked")
	defer reader.Close()

	scanner := bufio.NewScanner(reader)
	scanner.Split(scanChunks)
	scanner.Buffer(make([]byte, 4096), 1024*1024)

	for scanner.Scan() {
		chunk := scanner.Text()
		resp := ChatResponse{
			Model:     model,
			CreatedAt: time.Now(),
			Message:   Message{Role: "assistant", Content: chunk},
			Done:      false,
		}
		s.writeJSON(w, resp)
		flusher.Flush()
	}

	if err := scanner.Err(); err != nil {
		log.Printf("scanner error: %v", err)
	}

	resp := ChatResponse{
		Model:     model,
		CreatedAt: time.Now(),
		Message:   Message{Role: "assistant", Content: ""},
		Done:      true,
	}
	s.writeJSON(w, resp)
	flusher.Flush()
}

func (s *Server) syncChat(ctx context.Context, w http.ResponseWriter, model, prompt string, opts *RunOptions) {
	output, err := s.claude.Run(ctx, prompt, opts)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := ChatResponse{
		Model:     model,
		CreatedAt: time.Now(),
		Message:   Message{Role: "assistant", Content: output},
		Done:      true,
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (s *Server) handleGenerate(w http.ResponseWriter, r *http.Request) {
	var req GenerateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}

	if req.Prompt == "" {
		s.writeError(w, http.StatusBadRequest, "prompt required")
		return
	}

	opts := s.buildRunOptions(req.ToolOptions)
	ctx := r.Context()

	stream := true
	if req.Stream != nil {
		stream = *req.Stream
	}

	if req.RawOutput {
		s.streamRaw(ctx, w, req.Prompt, opts)
	} else if stream {
		s.streamGenerate(ctx, w, req.Model, req.Prompt, opts)
	} else {
		s.syncGenerate(ctx, w, req.Model, req.Prompt, opts)
	}
}

func (s *Server) streamGenerate(ctx context.Context, w http.ResponseWriter, model, prompt string, opts *RunOptions) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, "streaming not supported")
		return
	}

	reader, err := s.claude.Stream(ctx, prompt, opts)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Transfer-Encoding", "chunked")
	defer reader.Close()

	scanner := bufio.NewScanner(reader)
	scanner.Split(scanChunks)
	scanner.Buffer(make([]byte, 4096), 1024*1024)

	for scanner.Scan() {
		chunk := scanner.Text()
		resp := GenerateResponse{
			Model:     model,
			CreatedAt: time.Now(),
			Response:  chunk,
			Done:      false,
		}
		s.writeJSON(w, resp)
		flusher.Flush()
	}

	if err := scanner.Err(); err != nil {
		log.Printf("scanner error: %v", err)
	}

	resp := GenerateResponse{
		Model:     model,
		CreatedAt: time.Now(),
		Response:  "",
		Done:      true,
	}
	s.writeJSON(w, resp)
	flusher.Flush()
}

func (s *Server) syncGenerate(ctx context.Context, w http.ResponseWriter, model, prompt string, opts *RunOptions) {
	output, err := s.claude.Run(ctx, prompt, opts)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := GenerateResponse{
		Model:     model,
		CreatedAt: time.Now(),
		Response:  output,
		Done:      true,
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (s *Server) handleTags(w http.ResponseWriter, r *http.Request) {
	resp := TagsResponse{
		Models: []ModelInfo{
			{Name: "claude-code", ModifiedAt: time.Now(), Size: 0},
			{Name: "claude-code:opus", ModifiedAt: time.Now(), Size: 0},
			{Name: "claude-code:sonnet", ModifiedAt: time.Now(), Size: 0},
			{Name: "claude-code:haiku", ModifiedAt: time.Now(), Size: 0},
		},
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	resp := VersionResponse{Version: "claude-serve 0.2.0"}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

type HealthResponse struct {
	Status string `json:"status"`
	Claude string `json:"claude,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	resp := HealthResponse{Status: "ok"}

	// Check if Claude CLI is available
	path, err := exec.LookPath(s.cfg.ClaudePath)
	if err != nil {
		resp.Status = "degraded"
		resp.Error = "claude cli not found"
	} else {
		resp.Claude = path
	}

	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("write health response: %v", err)
	}
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write([]byte(openapiSpec)); err != nil {
		log.Printf("write openapi spec: %v", err)
	}
}

// OpenAI API handlers

func (s *Server) handleV1Chat(w http.ResponseWriter, r *http.Request) {
	var req V1ChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeV1Error(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	if len(req.Messages) == 0 {
		s.writeV1Error(w, http.StatusBadRequest, "invalid_request_error", "messages required")
		return
	}

	prompt := s.buildPrompt(req.Messages)
	opts := s.buildRunOptions(req.ToolOptions)
	model := req.Model
	if model == "" {
		model = "claude-code"
	}

	stream := true
	if req.Stream != nil {
		stream = *req.Stream
	}

	ctx := r.Context()
	if req.RawOutput {
		s.streamRaw(ctx, w, prompt, opts)
	} else if stream {
		s.streamV1Chat(ctx, w, model, prompt, opts)
	} else {
		s.syncV1Chat(ctx, w, model, prompt, opts)
	}
}

func (s *Server) streamV1Chat(ctx context.Context, w http.ResponseWriter, model, prompt string, opts *RunOptions) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeV1Error(w, http.StatusInternalServerError, "server_error", "streaming not supported")
		return
	}

	reader, err := s.claude.Stream(ctx, prompt, opts)
	if err != nil {
		s.writeV1Error(w, http.StatusInternalServerError, "server_error", err.Error())
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	defer reader.Close()

	id := "chatcmpl-" + time.Now().Format("20060102150405")
	created := time.Now().Unix()

	// Send initial role delta
	resp := V1ChatResponse{
		ID:      id,
		Object:  "chat.completion.chunk",
		Created: created,
		Model:   model,
		Choices: []V1Choice{{
			Index: 0,
			Delta: &V1Delta{Role: "assistant"},
		}},
	}
	s.writeSSE(w, resp)
	flusher.Flush()

	scanner := bufio.NewScanner(reader)
	scanner.Split(scanChunks)
	scanner.Buffer(make([]byte, 4096), 1024*1024)

	for scanner.Scan() {
		chunk := scanner.Text()
		resp := V1ChatResponse{
			ID:      id,
			Object:  "chat.completion.chunk",
			Created: created,
			Model:   model,
			Choices: []V1Choice{{
				Index: 0,
				Delta: &V1Delta{Content: chunk},
			}},
		}
		s.writeSSE(w, resp)
		flusher.Flush()
	}

	if err := scanner.Err(); err != nil {
		log.Printf("scanner error: %v", err)
	}

	// Send final chunk with finish_reason
	stop := "stop"
	resp = V1ChatResponse{
		ID:      id,
		Object:  "chat.completion.chunk",
		Created: created,
		Model:   model,
		Choices: []V1Choice{{
			Index:        0,
			Delta:        &V1Delta{},
			FinishReason: &stop,
		}},
	}
	s.writeSSE(w, resp)
	if _, err := w.Write([]byte("data: [DONE]\n\n")); err != nil {
		log.Printf("write done: %v", err)
	}
	flusher.Flush()
}

func (s *Server) syncV1Chat(ctx context.Context, w http.ResponseWriter, model, prompt string, opts *RunOptions) {
	output, err := s.claude.Run(ctx, prompt, opts)
	if err != nil {
		s.writeV1Error(w, http.StatusInternalServerError, "server_error", err.Error())
		return
	}

	stop := "stop"
	resp := V1ChatResponse{
		ID:      "chatcmpl-" + time.Now().Format("20060102150405"),
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   model,
		Choices: []V1Choice{{
			Index:        0,
			Message:      &Message{Role: "assistant", Content: output},
			FinishReason: &stop,
		}},
		Usage: &V1Usage{
			PromptTokens:     len(prompt) / 4,
			CompletionTokens: len(output) / 4,
			TotalTokens:      (len(prompt) + len(output)) / 4,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (s *Server) handleV1Models(w http.ResponseWriter, r *http.Request) {
	now := time.Now().Unix()
	resp := V1ModelsResponse{
		Object: "list",
		Data: []V1ModelInfo{
			{ID: "claude-code", Object: "model", Created: now, OwnedBy: "anthropic"},
			{ID: "claude-code:opus", Object: "model", Created: now, OwnedBy: "anthropic"},
			{ID: "claude-code:sonnet", Object: "model", Created: now, OwnedBy: "anthropic"},
			{ID: "claude-code:haiku", Object: "model", Created: now, OwnedBy: "anthropic"},
		},
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (s *Server) writeV1Error(w http.ResponseWriter, code int, errType, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	resp := V1ErrorResponse{
		Error: V1Error{
			Message: msg,
			Type:    errType,
			Code:    errType,
		},
	}
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode error response: %v", err)
	}
}

func (s *Server) writeSSE(w io.Writer, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Printf("json marshal: %v", err)
		return
	}
	if _, err := w.Write([]byte("data: ")); err != nil {
		log.Printf("write sse prefix: %v", err)
		return
	}
	if _, err := w.Write(data); err != nil {
		log.Printf("write sse data: %v", err)
		return
	}
	if _, err := w.Write([]byte("\n\n")); err != nil {
		log.Printf("write sse newlines: %v", err)
	}
}

func (s *Server) writeError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(ErrorResponse{Error: msg}); err != nil {
		log.Printf("encode error response: %v", err)
	}
}

func (s *Server) writeJSON(w io.Writer, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Printf("json marshal: %v", err)
		return
	}
	if _, err := w.Write(data); err != nil {
		log.Printf("write json: %v", err)
		return
	}
	if _, err := w.Write([]byte("\n")); err != nil {
		log.Printf("write newline: %v", err)
	}
}

func scanChunks(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}

	for i := 0; i < len(data); i++ {
		if data[i] == '.' || data[i] == '!' || data[i] == '?' || data[i] == '\n' {
			return i + 1, data[:i+1], nil
		}
	}

	if atEOF {
		return len(data), data, nil
	}

	if len(data) >= 1024*1024 {
		return len(data), data, nil
	}

	return 0, nil, nil
}
