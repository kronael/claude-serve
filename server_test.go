// Unit tests for server handlers.
// Tests HTTP routing, request parsing, response formatting.
// Does not test actual Claude CLI execution (see e2e tests).
//
// Additional test cases:
//   - buildRunOptions returns nil when all fields empty
//   - buildRunOptions returns RunOptions with all fields set
//   - ToolOptions embedded struct works in ChatRequest JSON parsing
//   - ToolOptions embedded struct works in GenerateRequest JSON parsing
//   - ToolOptions embedded struct works in V1ChatRequest JSON parsing

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthEndpoint(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("GET", "/health", nil)
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	if resp["status"] != "ok" {
		t.Errorf("expected status ok, got %s", resp["status"])
	}
}

func TestVersionEndpoint(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("GET", "/api/version", nil)
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	var resp VersionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	if resp.Version == "" {
		t.Error("expected version to be set")
	}
}

func TestTagsEndpoint(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("GET", "/api/tags", nil)
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	var resp TagsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	if len(resp.Models) == 0 {
		t.Error("expected at least one model")
	}

	found := false
	for _, m := range resp.Models {
		if m.Name == "claude-code" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected claude-code model in tags")
	}
}

func TestChatEndpoint_InvalidJSON(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("POST", "/api/chat", bytes.NewBufferString("not json"))
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

func TestChatEndpoint_EmptyMessages(t *testing.T) {
	server := newTestServer()

	body := `{"model":"claude-code","messages":[]}`
	req := httptest.NewRequest("POST", "/api/chat", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

func TestGenerateEndpoint_InvalidJSON(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("POST", "/api/generate", bytes.NewBufferString("not json"))
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

func TestGenerateEndpoint_EmptyPrompt(t *testing.T) {
	server := newTestServer()

	body := `{"model":"claude-code","prompt":""}`
	req := httptest.NewRequest("POST", "/api/generate", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

func TestBuildPrompt(t *testing.T) {
	server := newTestServer()

	messages := []Message{
		{Role: "system", Content: "You are helpful"},
		{Role: "user", Content: "Hello"},
	}

	prompt := server.buildPrompt(messages)

	if prompt == "" {
		t.Error("expected non-empty prompt")
	}

	if !bytes.Contains([]byte(prompt), []byte("[System]:")) {
		t.Error("expected system prefix in prompt")
	}

	if !bytes.Contains([]byte(prompt), []byte("[User]:")) {
		t.Error("expected user prefix in prompt")
	}
}

func TestScanChunks(t *testing.T) {
	tests := []struct {
		input    string
		expected []string
	}{
		{"Hello.", []string{"Hello."}},
		{"Hello. World.", []string{"Hello.", " World."}},
		{"Hello! World?", []string{"Hello!", " World?"}},
		{"Line1\nLine2", []string{"Line1\n", "Line2"}},
	}

	for _, tt := range tests {
		data := []byte(tt.input)
		var chunks []string

		for len(data) > 0 {
			advance, token, _ := scanChunks(data, true)
			if advance == 0 {
				break
			}
			if token != nil {
				chunks = append(chunks, string(token))
			}
			data = data[advance:]
		}

		if len(chunks) != len(tt.expected) {
			t.Errorf("input %q: expected %d chunks, got %d", tt.input, len(tt.expected), len(chunks))
			continue
		}

		for i, chunk := range chunks {
			if chunk != tt.expected[i] {
				t.Errorf("input %q chunk %d: expected %q, got %q", tt.input, i, tt.expected[i], chunk)
			}
		}
	}
}

// OpenAI /v1 API tests

func TestV1ModelsEndpoint(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("GET", "/v1/models", nil)
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	var resp V1ModelsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	if resp.Object != "list" {
		t.Errorf("expected object=list, got %s", resp.Object)
	}

	if len(resp.Data) == 0 {
		t.Error("expected at least one model")
	}

	found := false
	for _, m := range resp.Data {
		if m.ID == "claude-code" {
			found = true
			if m.OwnedBy != "anthropic" {
				t.Errorf("expected owned_by=anthropic, got %s", m.OwnedBy)
			}
			break
		}
	}
	if !found {
		t.Error("expected claude-code model")
	}
}

func TestV1ChatEndpoint_InvalidJSON(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewBufferString("not json"))
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}

	var resp V1ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	if resp.Error.Type != "invalid_request_error" {
		t.Errorf("expected error type invalid_request_error, got %s", resp.Error.Type)
	}
}

func TestV1ChatEndpoint_EmptyMessages(t *testing.T) {
	server := newTestServer()

	body := `{"model":"claude-code","messages":[]}`
	req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

func TestSessionsEndpoint(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("GET", "/v1/sessions", nil)
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	var resp struct {
		Sessions []struct {
			ID string `json:"id"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	// Sessions may be empty, but response must be valid
	if resp.Sessions == nil {
		t.Error("expected sessions array, got nil")
	}
}

func TestActiveSessionsEndpoint(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("GET", "/v1/active", nil)
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	var resp struct {
		Active []string `json:"active"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	// Active may be empty, but must be array not null
	if resp.Active == nil {
		t.Error("expected active array, got nil")
	}
}

func TestTagsEndpoint_HasHaiku(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("GET", "/api/tags", nil)
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	var resp TagsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	// Verify model count matches /v1/models
	if len(resp.Models) != 4 {
		t.Errorf("expected 4 models, got %d", len(resp.Models))
	}

	found := false
	for _, m := range resp.Models {
		if m.Name == "claude-code:haiku" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected claude-code:haiku model in tags")
	}
}

func TestBuildRunOptions_AllEmpty(t *testing.T) {
	server := newTestServer()

	opts := server.buildRunOptions(ToolOptions{})
	if opts != nil {
		t.Error("expected nil when all fields empty")
	}
}

func TestBuildRunOptions_WithValues(t *testing.T) {
	server := newTestServer()

	opts := server.buildRunOptions(ToolOptions{
		Tools:           "all",
		AllowedTools:    "Read,Write",
		DisallowedTools: "Bash",
		PermissionMode:  "bypassPermissions",
	})
	if opts == nil {
		t.Fatal("expected non-nil RunOptions")
	}
	if opts.Tools != "all" {
		t.Errorf("expected Tools=all, got %s", opts.Tools)
	}
	if opts.AllowedTools != "Read,Write" {
		t.Errorf("expected AllowedTools=Read,Write, got %s", opts.AllowedTools)
	}
	if opts.DisallowedTools != "Bash" {
		t.Errorf("expected DisallowedTools=Bash, got %s", opts.DisallowedTools)
	}
	if opts.PermissionMode != "bypassPermissions" {
		t.Errorf("expected PermissionMode=bypassPermissions, got %s", opts.PermissionMode)
	}
}

func TestBuildRunOptions_PartialValues(t *testing.T) {
	server := newTestServer()

	// Only tools set
	opts := server.buildRunOptions(ToolOptions{Tools: "computer"})
	if opts == nil {
		t.Fatal("expected non-nil RunOptions when tools set")
	}
	if opts.Tools != "computer" {
		t.Errorf("expected Tools=computer, got %s", opts.Tools)
	}

	// Only permission_mode set
	opts = server.buildRunOptions(ToolOptions{PermissionMode: "auto"})
	if opts == nil {
		t.Fatal("expected non-nil RunOptions when permission_mode set")
	}
	if opts.PermissionMode != "auto" {
		t.Errorf("expected PermissionMode=auto, got %s", opts.PermissionMode)
	}
}

func TestToolOptions_ChatRequest_JSONParsing(t *testing.T) {
	body := `{
		"model": "claude-code",
		"messages": [{"role": "user", "content": "test"}],
		"tools": "all",
		"allowed_tools": "Read,Write",
		"disallowed_tools": "Bash",
		"permission_mode": "bypassPermissions",
		"raw_output": true
	}`

	var req ChatRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	if req.Tools != "all" {
		t.Errorf("expected Tools=all, got %s", req.Tools)
	}
	if req.AllowedTools != "Read,Write" {
		t.Errorf("expected AllowedTools=Read,Write, got %s", req.AllowedTools)
	}
	if req.DisallowedTools != "Bash" {
		t.Errorf("expected DisallowedTools=Bash, got %s", req.DisallowedTools)
	}
	if req.PermissionMode != "bypassPermissions" {
		t.Errorf("expected PermissionMode=bypassPermissions, got %s", req.PermissionMode)
	}
	if !req.RawOutput {
		t.Error("expected RawOutput=true")
	}
}

func TestToolOptions_GenerateRequest_JSONParsing(t *testing.T) {
	body := `{
		"model": "claude-code",
		"prompt": "test",
		"tools": "computer"
	}`

	var req GenerateRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	if req.Tools != "computer" {
		t.Errorf("expected Tools=computer, got %s", req.Tools)
	}
}

func TestToolOptions_V1ChatRequest_JSONParsing(t *testing.T) {
	body := `{
		"model": "claude-code",
		"messages": [{"role": "user", "content": "test"}],
		"permission_mode": "auto"
	}`

	var req V1ChatRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	if req.PermissionMode != "auto" {
		t.Errorf("expected PermissionMode=auto, got %s", req.PermissionMode)
	}
}

func TestOpenAPIEndpoint(t *testing.T) {
	server := newTestServer()

	req := httptest.NewRequest("GET", "/openapi.json", nil)
	rec := httptest.NewRecorder()

	server.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("expected application/json, got %s", ct)
	}

	var spec map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	if spec["openapi"] != "3.0.3" {
		t.Errorf("expected openapi 3.0.3, got %v", spec["openapi"])
	}

	info, ok := spec["info"].(map[string]any)
	if !ok {
		t.Fatal("expected info object")
	}
	if info["title"] != "claude-serve API" {
		t.Errorf("expected title 'claude-serve API', got %v", info["title"])
	}
}

// OpenAI compatibility tests - FlexibleContent and FlexibleString

func TestFlexibleContent_String(t *testing.T) {
	body := `{"model":"claude-code","messages":[{"role":"user","content":"hello"}]}`
	var req V1ChatRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if string(req.Messages[0].Content) != "hello" {
		t.Errorf("expected 'hello', got %q", req.Messages[0].Content)
	}
}

func TestFlexibleContent_Array(t *testing.T) {
	body := `{"model":"claude-code","messages":[{"role":"user","content":[{"type":"text","text":"hello"},{"type":"text","text":"world"}]}]}`
	var req V1ChatRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	expected := "hello\nworld"
	if string(req.Messages[0].Content) != expected {
		t.Errorf("expected %q, got %q", expected, req.Messages[0].Content)
	}
}

func TestFlexibleContent_ArraySinglePart(t *testing.T) {
	body := `{"model":"claude-code","messages":[{"role":"user","content":[{"type":"text","text":"single"}]}]}`
	var req V1ChatRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if string(req.Messages[0].Content) != "single" {
		t.Errorf("expected 'single', got %q", req.Messages[0].Content)
	}
}

func TestFlexibleString_String(t *testing.T) {
	body := `{"model":"claude-code","messages":[{"role":"user","content":"hi"}],"tools":"read,write"}`
	var req V1ChatRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if string(req.Tools) != "read,write" {
		t.Errorf("expected 'read,write', got %q", req.Tools)
	}
}

func TestFlexibleString_Array(t *testing.T) {
	// OpenAI tools format - array of tool definitions, should be ignored
	body := `{"model":"claude-code","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"test"}}]}`
	var req V1ChatRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if string(req.Tools) != "" {
		t.Errorf("expected empty string for array tools, got %q", req.Tools)
	}
}

func newTestServer() *Server {
	cfg := &Config{
		Address:    "127.0.0.1:11435",
		ClaudePath: "echo",
		WorkingDir: "/tmp",
	}
	return NewServer(cfg, NewClaudeRunner(cfg))
}
