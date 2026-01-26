package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/swaggest/swgui/v5emb"
)

type Server struct {
	cfg      *Config
	claude   *ClaudeRunner
	mux      *http.ServeMux
	handler  http.Handler
	sessions sync.Map // map[string]*ClaudeSession
}

func NewServer(cfg *Config, claude *ClaudeRunner) *Server {
	server := &Server{
		cfg:    cfg,
		claude: claude,
		mux:    http.NewServeMux(),
	}
	server.routes()
	authHandler := AuthMiddleware(cfg.JWTSecret, server.mux)
	server.handler = CORSMiddleware(cfg, authHandler)
	return server
}

func CORSMiddleware(cfg *Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}

		// Dev mode (no auth): allow all origins
		// Production: allow same-host origins only
		devMode := cfg.JWTSecret == ""
		sameHost := strings.Contains(origin, r.Host)
		if devMode || sameHost {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}

		// Handle preflight
		if r.Method == "OPTIONS" {
			w.Header().Set("Access-Control-Allow-Methods",
				"GET, POST, PUT, DELETE, OPTIONS, PROPFIND, PROPPATCH, MKCOL, COPY, MOVE")
			w.Header().Set("Access-Control-Allow-Headers",
				"Authorization, Content-Type, Depth, Destination, Overwrite")
			w.Header().Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (server *Server) Addr() string {
	return server.cfg.Address
}

func (server *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	server.handler.ServeHTTP(w, r)
}

func (server *Server) routes() {
	// Ollama API
	server.mux.HandleFunc("POST /api/chat", server.handleChat)
	server.mux.HandleFunc("POST /api/generate", server.handleGenerate)
	server.mux.HandleFunc("GET /api/tags", server.handleTags)
	server.mux.HandleFunc("GET /api/version", server.handleVersion)

	// OpenAI API
	server.mux.HandleFunc("POST /v1/chat/completions", server.handleV1Chat)
	server.mux.HandleFunc("GET /v1/models", server.handleV1Models)

	// Claude Code API
	server.mux.HandleFunc("GET /v1/sessions", server.handleSessions)
	server.mux.HandleFunc("GET /v1/active", server.handleActiveSessions)
	server.mux.HandleFunc("GET /v1/claude-stream", server.handleWSStream)
	server.mux.HandleFunc("GET /v1/shell", server.handleShell)

	// Health
	server.mux.HandleFunc("GET /health", server.handleHealth)

	// Docs
	server.mux.HandleFunc("GET /openapi.json", server.handleOpenAPI)
	swaggerUI := v5emb.New("claude-serve", "/openapi.json", "/docs/")
	server.mux.Handle("GET /docs/", swaggerUI)
	server.mux.HandleFunc("GET /docs", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/docs/", http.StatusMovedPermanently)
	})
}

// ToolOptions are Claude CLI tool configuration options.
// Embedded in request types to avoid duplication.
type ToolOptions struct {
	RawOutput       bool           `json:"raw_output,omitempty"`
	Tools           FlexibleString `json:"tools,omitempty"`
	AllowedTools    string         `json:"allowed_tools,omitempty"`
	DisallowedTools string         `json:"disallowed_tools,omitempty"`
	PermissionMode  string         `json:"permission_mode,omitempty"`
	SystemPrompt    string         `json:"system_prompt,omitempty"`
}

// FlexibleString accepts string or ignores arrays (for OpenAI compatibility)
type FlexibleString string

func (fs *FlexibleString) UnmarshalJSON(data []byte) error {
	// Try string first
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*fs = FlexibleString(s)
		return nil
	}
	// Ignore arrays (OpenAI tools format)
	*fs = ""
	return nil
}

type ChatRequest struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Stream   *bool     `json:"stream"`
	ToolOptions
}

type Message struct {
	Role    string          `json:"role"`
	Content FlexibleContent `json:"content"`
}

// FlexibleContent handles OpenAI's content field which can be string or array
type FlexibleContent string

func (fc *FlexibleContent) UnmarshalJSON(data []byte) error {
	// Try string first
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*fc = FlexibleContent(s)
		return nil
	}

	// Try array of content parts
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &parts); err == nil {
		var texts []string
		for _, p := range parts {
			if p.Type == "text" {
				texts = append(texts, p.Text)
			}
		}
		*fc = FlexibleContent(strings.Join(texts, "\n"))
		return nil
	}

	return fmt.Errorf("content must be string or array of content parts")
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

func (server *Server) handleChat(writer http.ResponseWriter, request *http.Request) {
	var req ChatRequest
	if err := json.NewDecoder(request.Body).Decode(&req); err != nil {
		server.writeError(writer, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}

	if len(req.Messages) == 0 {
		server.writeError(writer, http.StatusBadRequest, "messages required")
		return
	}

	prompt := server.buildPrompt(req.Messages)
	opts := server.buildRunOptions(req.ToolOptions)

	stream := true
	if req.Stream != nil {
		stream = *req.Stream
	}

	ctx := request.Context()
	if req.RawOutput {
		server.streamRaw(ctx, writer, prompt, opts)
	} else if stream {
		server.streamChat(ctx, writer, req.Model, prompt, opts)
	} else {
		server.syncChat(ctx, writer, req.Model, prompt, opts)
	}
}

func (server *Server) buildRunOptions(toolOpts ToolOptions) *RunOptions {
	tools := string(toolOpts.Tools)
	if tools == "" && toolOpts.AllowedTools == "" &&
		toolOpts.DisallowedTools == "" && toolOpts.PermissionMode == "" &&
		toolOpts.SystemPrompt == "" {
		return nil
	}
	return &RunOptions{
		Tools:           tools,
		AllowedTools:    toolOpts.AllowedTools,
		DisallowedTools: toolOpts.DisallowedTools,
		PermissionMode:  toolOpts.PermissionMode,
		SystemPrompt:    toolOpts.SystemPrompt,
	}
}

func (server *Server) buildPrompt(messages []Message) string {
	var sb strings.Builder
	for _, m := range messages {
		if m.Role == "system" {
			sb.WriteString("[System]: ")
		} else if m.Role == "assistant" {
			sb.WriteString("[Assistant]: ")
		} else {
			sb.WriteString("[User]: ")
		}
		sb.WriteString(string(m.Content))
		sb.WriteString("\n\n")
	}
	return sb.String()
}

func (server *Server) streamRaw(ctx context.Context, writer http.ResponseWriter, prompt string, opts *RunOptions) {
	flusher, ok := writer.(http.Flusher)
	if !ok {
		server.writeError(writer, http.StatusInternalServerError, "streaming not supported")
		return
	}

	reader, err := server.claude.StreamJSON(ctx, prompt, opts)
	if err != nil {
		server.writeError(writer, http.StatusInternalServerError, err.Error())
		return
	}
	defer reader.Close()

	writer.Header().Set("Content-Type", "application/x-ndjson")
	writer.Header().Set("Transfer-Encoding", "chunked")

	buf := make([]byte, 4096)
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			writer.Write(buf[:n])
			flusher.Flush()
		}
		if err != nil {
			break
		}
	}
}

func (server *Server) streamChat(ctx context.Context, writer http.ResponseWriter, model, prompt string, opts *RunOptions) {
	flusher, ok := writer.(http.Flusher)
	if !ok {
		server.writeError(writer, http.StatusInternalServerError, "streaming not supported")
		return
	}

	reader, err := server.claude.Stream(ctx, prompt, opts)
	if err != nil {
		server.writeError(writer, http.StatusInternalServerError, err.Error())
		return
	}

	writer.Header().Set("Content-Type", "application/x-ndjson")
	writer.Header().Set("Transfer-Encoding", "chunked")
	defer reader.Close()

	scanner := bufio.NewScanner(reader)
	scanner.Split(scanChunks)
	scanner.Buffer(make([]byte, 4096), 1024*1024)

	for scanner.Scan() {
		chunk := scanner.Text()
		resp := ChatResponse{
			Model:     model,
			CreatedAt: time.Now(),
			Message:   Message{Role: "assistant", Content: FlexibleContent(chunk)},
			Done:      false,
		}
		server.writeJSON(writer, resp)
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
	server.writeJSON(writer, resp)
	flusher.Flush()
}

func (server *Server) syncChat(ctx context.Context, writer http.ResponseWriter, model, prompt string, opts *RunOptions) {
	output, err := server.claude.Run(ctx, prompt, opts)
	if err != nil {
		server.writeError(writer, http.StatusInternalServerError, err.Error())
		return
	}

	resp := ChatResponse{
		Model:     model,
		CreatedAt: time.Now(),
		Message:   Message{Role: "assistant", Content: FlexibleContent(output)},
		Done:      true,
	}
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (server *Server) handleGenerate(writer http.ResponseWriter, request *http.Request) {
	var req GenerateRequest
	if err := json.NewDecoder(request.Body).Decode(&req); err != nil {
		server.writeError(writer, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}

	if req.Prompt == "" {
		server.writeError(writer, http.StatusBadRequest, "prompt required")
		return
	}

	opts := server.buildRunOptions(req.ToolOptions)
	ctx := request.Context()

	stream := true
	if req.Stream != nil {
		stream = *req.Stream
	}

	if req.RawOutput {
		server.streamRaw(ctx, writer, req.Prompt, opts)
	} else if stream {
		server.streamGenerate(ctx, writer, req.Model, req.Prompt, opts)
	} else {
		server.syncGenerate(ctx, writer, req.Model, req.Prompt, opts)
	}
}

func (server *Server) streamGenerate(ctx context.Context, writer http.ResponseWriter, model, prompt string, opts *RunOptions) {
	flusher, ok := writer.(http.Flusher)
	if !ok {
		server.writeError(writer, http.StatusInternalServerError, "streaming not supported")
		return
	}

	reader, err := server.claude.Stream(ctx, prompt, opts)
	if err != nil {
		server.writeError(writer, http.StatusInternalServerError, err.Error())
		return
	}

	writer.Header().Set("Content-Type", "application/x-ndjson")
	writer.Header().Set("Transfer-Encoding", "chunked")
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
		server.writeJSON(writer, resp)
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
	server.writeJSON(writer, resp)
	flusher.Flush()
}

func (server *Server) syncGenerate(ctx context.Context, writer http.ResponseWriter, model, prompt string, opts *RunOptions) {
	output, err := server.claude.Run(ctx, prompt, opts)
	if err != nil {
		server.writeError(writer, http.StatusInternalServerError, err.Error())
		return
	}

	resp := GenerateResponse{
		Model:     model,
		CreatedAt: time.Now(),
		Response:  output,
		Done:      true,
	}
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (server *Server) handleTags(writer http.ResponseWriter, request *http.Request) {
	resp := TagsResponse{
		Models: []ModelInfo{
			{Name: "claude-code", ModifiedAt: time.Now(), Size: 0},
			{Name: "claude-code:opus", ModifiedAt: time.Now(), Size: 0},
			{Name: "claude-code:sonnet", ModifiedAt: time.Now(), Size: 0},
			{Name: "claude-code:haiku", ModifiedAt: time.Now(), Size: 0},
		},
	}
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (server *Server) handleVersion(writer http.ResponseWriter, request *http.Request) {
	resp := VersionResponse{Version: "claude-serve 0.2.0"}
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

type HealthResponse struct {
	Status string `json:"status"`
	Claude string `json:"claude,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (server *Server) handleHealth(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")

	resp := HealthResponse{Status: "ok"}

	// Check if Claude CLI is available
	path, err := exec.LookPath(server.cfg.ClaudePath)
	if err != nil {
		resp.Status = "degraded"
		resp.Error = "claude cli not found"
	} else {
		resp.Claude = path
	}

	if err := json.NewEncoder(writer).Encode(resp); err != nil {
		log.Printf("write health response: %v", err)
	}
}

func (server *Server) handleOpenAPI(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	if _, err := writer.Write([]byte(openapiSpec)); err != nil {
		log.Printf("write openapi spec: %v", err)
	}
}

// OpenAI API handlers

func (server *Server) handleV1Chat(writer http.ResponseWriter, request *http.Request) {
	var req V1ChatRequest
	if err := json.NewDecoder(request.Body).Decode(&req); err != nil {
		server.writeV1Error(writer, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	if len(req.Messages) == 0 {
		server.writeV1Error(writer, http.StatusBadRequest, "invalid_request_error", "messages required")
		return
	}

	prompt := server.buildPrompt(req.Messages)
	opts := server.buildRunOptions(req.ToolOptions)
	model := req.Model
	if model == "" {
		model = "claude-code"
	}

	stream := true
	if req.Stream != nil {
		stream = *req.Stream
	}

	ctx := request.Context()
	if req.RawOutput {
		server.streamRaw(ctx, writer, prompt, opts)
	} else if stream {
		server.streamV1Chat(ctx, writer, model, prompt, opts)
	} else {
		server.syncV1Chat(ctx, writer, model, prompt, opts)
	}
}

func (server *Server) streamV1Chat(ctx context.Context, writer http.ResponseWriter, model, prompt string, opts *RunOptions) {
	flusher, ok := writer.(http.Flusher)
	if !ok {
		server.writeV1Error(writer, http.StatusInternalServerError, "server_error", "streaming not supported")
		return
	}

	reader, err := server.claude.Stream(ctx, prompt, opts)
	if err != nil {
		server.writeV1Error(writer, http.StatusInternalServerError, "server_error", err.Error())
		return
	}

	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-cache")
	writer.Header().Set("Connection", "keep-alive")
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
	server.writeSSE(writer, resp)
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
		server.writeSSE(writer, resp)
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
	server.writeSSE(writer, resp)
	if _, err := writer.Write([]byte("data: [DONE]\n\n")); err != nil {
		log.Printf("write done: %v", err)
	}
	flusher.Flush()
}

func (server *Server) syncV1Chat(ctx context.Context, writer http.ResponseWriter, model, prompt string, opts *RunOptions) {
	output, err := server.claude.Run(ctx, prompt, opts)
	if err != nil {
		server.writeV1Error(writer, http.StatusInternalServerError, "server_error", err.Error())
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
			Message:      &Message{Role: "assistant", Content: FlexibleContent(output)},
			FinishReason: &stop,
		}},
		Usage: &V1Usage{
			PromptTokens:     len(prompt) / 4,
			CompletionTokens: len(output) / 4,
			TotalTokens:      (len(prompt) + len(output)) / 4,
		},
	}
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (server *Server) handleV1Models(writer http.ResponseWriter, request *http.Request) {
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
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (server *Server) writeV1Error(writer http.ResponseWriter, code int, errType, msg string) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(code)
	resp := V1ErrorResponse{
		Error: V1Error{
			Message: msg,
			Type:    errType,
			Code:    errType,
		},
	}
	if err := json.NewEncoder(writer).Encode(resp); err != nil {
		log.Printf("encode error response: %v", err)
	}
}

func (server *Server) writeSSE(writer io.Writer, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Printf("json marshal: %v", err)
		return
	}
	if _, err := writer.Write([]byte("data: ")); err != nil {
		log.Printf("write sse prefix: %v", err)
		return
	}
	if _, err := writer.Write(data); err != nil {
		log.Printf("write sse data: %v", err)
		return
	}
	if _, err := writer.Write([]byte("\n\n")); err != nil {
		log.Printf("write sse newlines: %v", err)
	}
}

func (server *Server) writeError(writer http.ResponseWriter, code int, msg string) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(code)
	if err := json.NewEncoder(writer).Encode(ErrorResponse{Error: msg}); err != nil {
		log.Printf("encode error response: %v", err)
	}
}

func (server *Server) writeJSON(writer io.Writer, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Printf("json marshal: %v", err)
		return
	}
	if _, err := writer.Write(data); err != nil {
		log.Printf("write json: %v", err)
		return
	}
	if _, err := writer.Write([]byte("\n")); err != nil {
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
