// End-to-end tests for claude-serve.
// These tests start a real server and make HTTP requests.
// Requires Claude CLI to be installed for full testing.

package tests

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"
)

var serverURL = "http://127.0.0.1:11436"

func TestMain(m *testing.M) {
	// Skip e2e tests if running in short mode
	// Check env var since testing.Short() can't be called before Parse
	for _, arg := range os.Args {
		if arg == "-test.short" || arg == "--test.short" {
			os.Exit(0)
		}
	}

	// Check if binary exists
	if _, err := os.Stat("../tmp/claude-serve"); os.IsNotExist(err) {
		// Try to build
		cmd := exec.Command("go", "build", "-o", "../tmp/claude-serve", "..")
		if err := cmd.Run(); err != nil {
			panic("failed to build: " + err.Error())
		}
	}

	// Start server in background
	cmd := exec.Command("../tmp/claude-serve")
	cmd.Env = append(os.Environ(), "ADDRESS=127.0.0.1:11436")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		panic("failed to start server: " + err.Error())
	}

	// Wait for server to be ready
	ready := false
	for i := 0; i < 50; i++ {
		resp, err := http.Get(serverURL + "/health")
		if err == nil && resp.StatusCode == 200 {
			resp.Body.Close()
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	if !ready {
		cmd.Process.Kill()
		panic("server did not start in time")
	}

	// Run tests
	code := m.Run()

	// Cleanup
	cmd.Process.Kill()
	cmd.Wait()

	os.Exit(code)
}

func TestE2E_Health(t *testing.T) {
	resp, err := http.Get(serverURL + "/health")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}

	body, _ := io.ReadAll(resp.Body)
	if !bytes.Contains(body, []byte("ok")) {
		t.Errorf("expected ok in body, got %s", body)
	}
}

func TestE2E_Version(t *testing.T) {
	resp, err := http.Get(serverURL + "/api/version")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}

	var result map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	if result["version"] == "" {
		t.Error("expected version to be set")
	}
}

func TestE2E_Tags(t *testing.T) {
	resp, err := http.Get(serverURL + "/api/tags")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}

	var result struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	if len(result.Models) == 0 {
		t.Error("expected at least one model")
	}
}

func TestE2E_ChatValidation(t *testing.T) {
	// Test empty messages
	body := bytes.NewBufferString(`{"model":"claude-code","messages":[]}`)
	resp, err := http.Post(serverURL+"/api/chat", "application/json", body)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", resp.StatusCode)
	}
}

func TestE2E_GenerateValidation(t *testing.T) {
	// Test empty prompt
	body := bytes.NewBufferString(`{"model":"claude-code","prompt":""}`)
	resp, err := http.Post(serverURL+"/api/generate", "application/json", body)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", resp.StatusCode)
	}
}

func TestE2E_ChatWithClaude(t *testing.T) {
	// Skip if claude is not available
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI not found, skipping")
	}

	body := bytes.NewBufferString(`{
		"model": "claude-code",
		"messages": [{"role": "user", "content": "Say hello in one word"}],
		"stream": false
	}`)

	resp, err := http.Post(serverURL+"/api/chat", "application/json", body)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, bodyBytes)
	}

	var result struct {
		Model   string `json:"model"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
		Done bool `json:"done"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("invalid json: %v", err)
	}

	if result.Message.Content == "" {
		t.Error("expected non-empty response content")
	}

	if !result.Done {
		t.Error("expected done to be true")
	}
}
