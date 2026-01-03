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
	"golang.org/x/net/webdav"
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
	ID       string
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   io.ReadCloser
	cancel   context.CancelFunc
	workDir  string
	davLocks webdav.LockSystem
	mu       sync.Mutex
}

type SessionInfo struct {
	ID         string    `json:"id"`
	ModifiedAt time.Time `json:"modified_at"`
	Size       int64     `json:"size"`
}

type SessionsResponse struct {
	Sessions []SessionInfo `json:"sessions"`
}

type ActiveSessionsResponse struct {
	Active []string `json:"active"`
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

func (server *Server) handleActiveSessions(writer http.ResponseWriter, request *http.Request) {
	active := []string{}
	server.sessions.Range(func(key, _ any) bool {
		active = append(active, key.(string))
		return true
	})
	writer.Header().Set("Content-Type", "application/json")
	json.NewEncoder(writer).Encode(ActiveSessionsResponse{Active: active})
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

	session, err := server.startClaudeSession(ctx, request.URL.Query().Get("resume"))
	if err != nil {
		server.wsError(conn, "failed to start claude: "+err.Error())
		return
	}
	defer func() {
		session.Close()
		server.sessions.Delete(session.ID)
	}()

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

	args := []string{
		"--print", "--output-format", "stream-json",
		"--input-format", "stream-json", "--verbose",
	}
	if resume != "" {
		args = append(args, "--resume", resume)
	}

	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, server.cfg.ClaudePath, args...)
	cmd.Dir = dir

	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}

	id := strings.TrimPrefix(filepath.Base(dir), "claude-ws-")
	session := &ClaudeSession{
		ID:       id,
		cmd:      cmd,
		stdin:    stdin,
		stdout:   stdout,
		cancel:   cancel,
		workDir:  dir,
		davLocks: webdav.NewMemLS(),
	}
	server.sessions.Store(id, session)
	return session, nil
}

func (session *ClaudeSession) Close() {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.cancel == nil {
		return
	}
	session.cancel()
	session.cancel = nil
	session.stdin.Close()
	session.stdout.Close()
	session.cmd.Wait()
}

func (server *Server) wsError(conn *websocket.Conn, msg string) {
	data, _ := json.Marshal(map[string]string{"type": "error", "error": msg})
	conn.WriteMessage(websocket.TextMessage, data)
}

func (server *Server) handleSessionFiles(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	val, ok := server.sessions.Load(id)
	if !ok {
		http.Error(writer, "session not found", http.StatusNotFound)
		return
	}
	session := val.(*ClaudeSession)

	handler := &webdav.Handler{
		FileSystem: webdav.Dir(session.workDir),
		LockSystem: session.davLocks,
		Prefix:     "/v1/sessions/" + id + "/files",
	}
	handler.ServeHTTP(writer, request)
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
