package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

type Server struct {
	cfg    *Config
	claude *ClaudeRunner
	mux    *http.ServeMux
}

func NewServer(cfg *Config, claude *ClaudeRunner) *Server {
	s := &Server{
		cfg:    cfg,
		claude: claude,
		mux:    http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) Addr() string {
	return s.cfg.Address
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("POST /api/chat", s.handleChat)
	s.mux.HandleFunc("POST /api/generate", s.handleGenerate)
	s.mux.HandleFunc("GET /api/tags", s.handleTags)
	s.mux.HandleFunc("GET /api/version", s.handleVersion)
	s.mux.HandleFunc("GET /health", s.handleHealth)
}

type ChatRequest struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Stream   *bool     `json:"stream"`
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

	stream := true
	if req.Stream != nil {
		stream = *req.Stream
	}

	ctx := r.Context()
	if stream {
		s.streamChat(ctx, w, req.Model, prompt)
	} else {
		s.syncChat(ctx, w, req.Model, prompt)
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

func (s *Server) streamChat(ctx context.Context, w http.ResponseWriter, model, prompt string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, "streaming not supported")
		return
	}

	reader, err := s.claude.Stream(ctx, prompt)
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

func (s *Server) syncChat(ctx context.Context, w http.ResponseWriter, model, prompt string) {
	output, err := s.claude.Run(ctx, prompt)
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

	output, err := s.claude.Run(r.Context(), req.Prompt)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := GenerateResponse{
		Model:     req.Model,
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
		},
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	resp := VersionResponse{Version: "claude-serve 0.1.0"}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write([]byte(`{"status":"ok"}`)); err != nil {
		log.Printf("write health response: %v", err)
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
