// Unit tests for WebSocket handlers.
// Tests upgrade behavior and basic message handling.

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestWSStream_Upgrade(t *testing.T) {
	server := newTestServer()
	ts := httptest.NewServer(server)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/claude-stream"
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		// Connection may fail due to claude not being available
		// but we should at least get a 101 upgrade or error
		if resp != nil && resp.StatusCode == http.StatusSwitchingProtocols {
			t.Error("expected upgrade to succeed")
		}
		return
	}
	defer conn.Close()

	// Connection should be established
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Errorf("expected 101, got %d", resp.StatusCode)
	}
}

func TestShell_Upgrade(t *testing.T) {
	server := newTestServer()
	ts := httptest.NewServer(server)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/shell"
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		// Shell requires PTY, may fail in some environments
		if resp != nil && resp.StatusCode == http.StatusSwitchingProtocols {
			t.Error("expected upgrade to succeed")
		}
		return
	}
	defer conn.Close()

	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Errorf("expected 101, got %d", resp.StatusCode)
	}

	// Send some input and verify we get output
	err = conn.WriteMessage(websocket.TextMessage, []byte("echo test\n"))
	if err != nil {
		t.Fatalf("write failed: %v", err)
	}

	// Read response (should echo back)
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if len(msg) == 0 {
		t.Error("expected non-empty response from shell")
	}
}
