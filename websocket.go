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
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

type ClaudeSession struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	cancel context.CancelFunc
	mu     sync.Mutex
}

type SessionInfo struct {
	ID         string    `json:"id"`
	ModifiedAt time.Time `json:"modified_at"`
	Size       int64     `json:"size"`
}

type SessionsResponse struct {
	Sessions []SessionInfo `json:"sessions"`
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	home, err := os.UserHomeDir()
	if err != nil {
		s.writeV1Error(w, http.StatusInternalServerError, "server_error", err.Error())
		return
	}

	cwd, err := os.Getwd()
	if err != nil {
		s.writeV1Error(w, http.StatusInternalServerError, "server_error", err.Error())
		return
	}

	projectDir := strings.ReplaceAll(cwd, "/", "-")
	sessionsPath := filepath.Join(home, ".claude", "projects", projectDir)

	entries, err := os.ReadDir(sessionsPath)
	if err != nil {
		if os.IsNotExist(err) {
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(SessionsResponse{Sessions: []SessionInfo{}}); err != nil {
				log.Printf("encode sessions: %v", err)
			}
			return
		}
		s.writeV1Error(w, http.StatusInternalServerError, "server_error", err.Error())
		return
	}

	var sessions []SessionInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}

		info, err := e.Info()
		if err != nil {
			continue
		}

		if info.Size() == 0 {
			continue
		}

		id := strings.TrimSuffix(e.Name(), ".jsonl")
		sessions = append(sessions, SessionInfo{
			ID:         id,
			ModifiedAt: info.ModTime(),
			Size:       info.Size(),
		})
	}

	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].ModifiedAt.After(sessions[j].ModifiedAt)
	})

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(SessionsResponse{Sessions: sessions}); err != nil {
		log.Printf("encode sessions: %v", err)
	}
}

func (s *Server) handleWSStream(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("websocket upgrade: %v", err)
		return
	}
	defer conn.Close()

	sessionID := r.URL.Query().Get("session")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	session, err := s.startClaudeSession(ctx, sessionID)
	if err != nil {
		s.wsError(conn, "failed to start claude: "+err.Error())
		return
	}
	defer session.Close()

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

func (s *Server) startClaudeSession(ctx context.Context, resumeID string) (*ClaudeSession, error) {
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

	if resumeID != "" {
		args = append(args, "--resume", resumeID)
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

// Shell WebSocket - raw PTY over WebSocket for xterm.js

type ShellResize struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

func (s *Server) handleShell(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("shell ws upgrade: %v", err)
		return
	}
	defer conn.Close()

	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/bash"
	}

	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		s.wsError(conn, "failed to start shell: "+err.Error())
		return
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	// PTY -> WebSocket (text mode for xterm.js)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := ptmx.Read(buf)
			if err != nil {
				return
			}
			if err := conn.WriteMessage(websocket.TextMessage, buf[:n]); err != nil {
				return
			}
		}
	}()

	// WebSocket -> PTY
	for {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			return
		}

		if msgType == websocket.TextMessage {
			// Check for resize command
			var resize ShellResize
			if json.Unmarshal(data, &resize) == nil && resize.Cols > 0 && resize.Rows > 0 {
				pty.Setsize(ptmx, &pty.Winsize{
					Cols: uint16(resize.Cols),
					Rows: uint16(resize.Rows),
				})
				continue
			}
		}

		if _, err := ptmx.Write(data); err != nil {
			return
		}
	}
}
