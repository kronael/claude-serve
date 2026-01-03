package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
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

func newUpgrader(cfg *Config) websocket.Upgrader {
	return websocket.Upgrader{
		CheckOrigin: func(request *http.Request) bool {
			// In dev mode (no auth), allow all origins
			if cfg.JWTSecret == "" {
				return true
			}
			// In production, validate origin matches host
			origin := request.Header.Get("Origin")
			if origin == "" {
				return true // No origin header (non-browser)
			}
			host := request.Host
			return strings.Contains(origin, host)
		},
	}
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

func (server *Server) handleSessions(writer http.ResponseWriter, request *http.Request) {
	home, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	path := filepath.Join(home, ".claude", "projects", strings.ReplaceAll(cwd, "/", "-"))

	entries, err := os.ReadDir(path)
	if err != nil {
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(SessionsResponse{Sessions: []SessionInfo{}})
		return
	}

	var sessions []SessionInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() == 0 {
			continue
		}
		sessions = append(sessions, SessionInfo{
			ID:         strings.TrimSuffix(e.Name(), ".jsonl"),
			ModifiedAt: info.ModTime(),
			Size:       info.Size(),
		})
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].ModifiedAt.After(sessions[j].ModifiedAt)
	})

	writer.Header().Set("Content-Type", "application/json")
	json.NewEncoder(writer).Encode(SessionsResponse{Sessions: sessions})
}

func (server *Server) handleWSStream(writer http.ResponseWriter, request *http.Request) {
	upgrader := newUpgrader(server.cfg)
	conn, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()

	session, err := server.startClaudeSession(ctx, request.URL.Query().Get("session"))
	if err != nil {
		server.wsError(conn, "failed to start claude: "+err.Error())
		return
	}
	defer session.Close()

	go func() {
		scanner := bufio.NewScanner(session.stdout)
		scanner.Buffer(make([]byte, 64*1024), 1<<20)
		for scanner.Scan() {
			if line := scanner.Bytes(); len(line) > 0 {
				if conn.WriteMessage(websocket.TextMessage, line) != nil {
					cancel()
					return
				}
			}
		}
	}()

	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		session.mu.Lock()
		session.stdin.Write(msg)
		session.stdin.Write([]byte("\n"))
		session.mu.Unlock()
	}
}

func (server *Server) startClaudeSession(ctx context.Context, resume string) (*ClaudeSession, error) {
	dir, err := os.MkdirTemp(server.cfg.WorkingDir, "claude-ws-")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	cleanup := func() { cancel(); os.RemoveAll(dir) }

	args := []string{"--print", "--output-format", "stream-json", "--input-format", "stream-json", "--verbose"}
	if resume != "" {
		args = append(args, "--resume", resume)
	}

	cmd := exec.CommandContext(ctx, server.cfg.ClaudePath, args...)
	cmd.Dir = dir

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		cleanup()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		cleanup()
		return nil, err
	}

	sess := &ClaudeSession{cmd: cmd, stdin: stdin, stdout: stdout, cancel: cancel}
	go func() { <-ctx.Done(); sess.Close(); os.RemoveAll(dir) }()
	return sess, nil
}

func (session *ClaudeSession) Close() error {
	session.cancel()
	session.stdin.Close()
	session.stdout.Close()
	return session.cmd.Wait()
}

func (server *Server) wsError(conn *websocket.Conn, msg string) {
	data, _ := json.Marshal(map[string]string{"type": "error", "error": msg})
	conn.WriteMessage(websocket.TextMessage, data)
}

type shellResize struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

func (server *Server) handleShell(writer http.ResponseWriter, request *http.Request) {
	upgrader := newUpgrader(server.cfg)
	conn, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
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
		server.wsError(conn, "failed to start shell: "+err.Error())
		return
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := ptmx.Read(buf)
			if err != nil {
				return
			}
			if conn.WriteMessage(websocket.TextMessage, buf[:n]) != nil {
				return
			}
		}
	}()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var sz shellResize
		if json.Unmarshal(data, &sz) == nil && sz.Cols > 0 && sz.Rows > 0 {
			pty.Setsize(ptmx, &pty.Winsize{Cols: uint16(sz.Cols), Rows: uint16(sz.Rows)})
			continue
		}
		if _, err := ptmx.Write(data); err != nil {
			return
		}
	}
}
