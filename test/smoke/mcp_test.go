// Smoke test for D2: MCP session.send context cancellation must fire
// Interrupt on the underlying claude session, not let the turn run to
// completion.
package smoke

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	mcpgo "github.com/mark3labs/mcp-go/mcp"

	"github.com/onvos/claude-serve/internal/mcp"
	"github.com/onvos/claude-serve/internal/session"
)

func TestMCPCancelInterrupts(t *testing.T) {
	requireSmoke(t)

	mgr := session.NewManager()
	defer mgr.CloseAll()
	srv := mcp.NewServer(mgr)

	cl, err := mcpclient.NewInProcessClient(srv)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	startCtx, startCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer startCancel()
	if err := cl.Start(startCtx); err != nil {
		t.Fatalf("start: %v", err)
	}
	initReq := mcpgo.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcpgo.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcpgo.Implementation{Name: "test", Version: "0.0.1"}
	if _, err := cl.Initialize(startCtx, initReq); err != nil {
		t.Fatalf("init: %v", err)
	}

	// Create a session.
	createReq := mcpgo.CallToolRequest{}
	createReq.Params.Name = "session.create"
	createReq.Params.Arguments = map[string]any{
		"model": model,
		"cwd":   t.TempDir(),
	}
	createRes, err := cl.CallTool(startCtx, createReq)
	if err != nil {
		t.Fatalf("session.create: %v", err)
	}
	var createBody struct {
		SessionID string `json:"session_id"`
	}
	if len(createRes.Content) == 0 {
		t.Fatalf("session.create returned no content")
	}
	tc, ok := createRes.Content[0].(mcpgo.TextContent)
	if !ok {
		t.Fatalf("session.create content type: %T", createRes.Content[0])
	}
	if err := json.Unmarshal([]byte(tc.Text), &createBody); err != nil {
		t.Fatalf("parse create: %v", err)
	}
	if createBody.SessionID == "" {
		t.Fatal("session.create did not return session_id")
	}

	// Fire session.send with a long-counting prompt; cancel after 1s.
	sendCtx, sendCancel := context.WithCancel(context.Background())
	sendReq := mcpgo.CallToolRequest{}
	sendReq.Params.Name = "session.send"
	sendReq.Params.Arguments = map[string]any{
		"session_id": createBody.SessionID,
		"text":       "Count slowly from 1 to 500 in English words, one per line.",
	}

	sendDone := make(chan struct{})
	go func() {
		defer close(sendDone)
		_, _ = cl.CallTool(sendCtx, sendReq)
	}()

	// Give it time to start the turn (claude spawn + first events).
	time.Sleep(8 * time.Second)
	t0 := time.Now()
	sendCancel()

	// Without D2's steerer, the in-flight turn keeps running for 60s+.
	// With the steerer, the turn ends within a few seconds and the
	// session's turn count advances.
	listCtx, listCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer listCancel()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if mgr := mgr; mgr != nil {
			s, ok := mgr.Get(createBody.SessionID)
			if ok && s.Turns() >= 1 {
				t.Logf("D2 verified: MCP cancel interrupted turn in %v", time.Since(t0))
				_ = listCtx
				select {
				case <-sendDone:
				case <-time.After(5 * time.Second):
				}
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("MCP session.send cancel did NOT interrupt — turns never advanced (D2 regressed)")
}
