package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"sync"

	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true // Allow all origins for now
	},
}

// ClaudeSession manages a bidirectional claude CLI process
type ClaudeSession struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	cancel context.CancelFunc
	mu     sync.Mutex
}

// WSMessage represents messages to/from WebSocket
type WSMessage struct {
	Type    string          `json:"type"`
	Content string          `json:"content,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (s *Server) handleWSStream(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("websocket upgrade: %v", err)
		return
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	session, err := s.startClaudeSession(ctx)
	if err != nil {
		s.wsError(conn, "failed to start claude: "+err.Error())
		return
	}
	defer session.Close()

	// Read from claude stdout and send to WebSocket
	go func() {
		scanner := bufio.NewScanner(session.stdout)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Bytes()
			if len(line) == 0 {
				continue
			}
			if err := conn.WriteMessage(websocket.TextMessage, line); err != nil {
				log.Printf("ws write: %v", err)
				cancel()
				return
			}
		}
		if err := scanner.Err(); err != nil {
			log.Printf("stdout scanner: %v", err)
		}
	}()

	// Read from WebSocket and send to claude stdin
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway) {
				log.Printf("ws read: %v", err)
			}
			return
		}

		session.mu.Lock()
		_, err = session.stdin.Write(msg)
		if err == nil {
			_, err = session.stdin.Write([]byte("\n"))
		}
		session.mu.Unlock()

		if err != nil {
			log.Printf("stdin write: %v", err)
			return
		}
	}
}

func (s *Server) startClaudeSession(ctx context.Context) (*ClaudeSession, error) {
	dir, err := os.MkdirTemp(s.cfg.WorkingDir, "claude-ws-")
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)

	args := []string{
		"--print",
		"--output-format", "stream-json",
		"--input-format", "stream-json",
		"--verbose",
	}

	cmd := exec.CommandContext(ctx, s.cfg.ClaudePath, args...)
	cmd.Dir = dir

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}

	session := &ClaudeSession{
		cmd:    cmd,
		stdin:  stdin,
		stdout: stdout,
		cancel: cancel,
	}

	// Cleanup on context done
	go func() {
		<-ctx.Done()
		session.Close()
		os.RemoveAll(dir)
	}()

	return session, nil
}

func (s *ClaudeSession) Close() error {
	s.cancel()
	s.stdin.Close()
	s.stdout.Close()
	return s.cmd.Wait()
}

func (s *Server) wsError(conn *websocket.Conn, msg string) {
	resp := map[string]any{
		"type":  "error",
		"error": msg,
	}
	data, _ := json.Marshal(resp)
	conn.WriteMessage(websocket.TextMessage, data)
}
