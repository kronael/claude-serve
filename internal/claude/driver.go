// Package claude drives the local `claude` CLI over its bidirectional NDJSON
// protocol. Same wire format the Anthropic Agent SDK and the VS Code chat
// panel use: no -p, no TUI.
//
// Spawn argv:
//
//	claude --input-format stream-json --output-format stream-json --verbose
//	       --model <model> [--session-id <uuid>] [--resume <id>]
//	       [--mcp-config <path>] [--permission-mode <mode>]
//
// stdin (one JSON object per line):
//
//	user message: {"type":"user","message":{...},"parent_tool_use_id":null,"session_id":""}
//	control:      {"request_id":"<uuid>","type":"control_request","request":{"subtype":"interrupt"}}
//
// stdout (one JSON object per line):
//
//	system/init, rate_limit_event, assistant, tool_use, tool_result,
//	result, control_response, keep_alive
//
// End-of-turn = `result` event. Atomic, not a timing heuristic.
package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	defaultBinary = "claude"
	stderrCap     = 8 << 10 // 8 KiB ring
)

// Config drives Spawn. Model is required; cwd defaults to the current dir.
type Config struct {
	Binary         string   // default: "claude"
	Model          string   // sonnet | opus | haiku (required)
	Cwd            string   // default: ""
	SessionID      string   // --session-id <uuid>
	Resume         string   // --resume <id>
	MCPConfig      string   // --mcp-config <path>
	PermissionMode string   // --permission-mode <mode>
	AddDirs        []string // --add-dir <path>...
	ExtraArgs      []string // appended verbatim
	Env            []string // additional env vars ("KEY=VALUE"); merged with os.Environ()
}

// Event is a parsed line from claude's stdout. RawType is the top-level "type".
// Raw is the full parsed object (use for fidelity); helpers below extract common fields.
type Event struct {
	RawType string
	Raw     map[string]any
}

// Driver owns one `claude` subprocess and its NDJSON pipes.
type Driver struct {
	cfg Config

	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	stderr  io.ReadCloser
	scanner *bufio.Scanner
	writeMu sync.Mutex

	events chan Event
	done   chan struct{}

	pendingMu sync.Mutex
	pending   map[string]chan map[string]any

	stderrMu  sync.Mutex
	stderrBuf []byte

	exitErr   error
	closeOnce sync.Once
}

// Spawn starts the subprocess and begins draining stdout into the events
// channel and stderr into the ring buffer. The caller is responsible for
// invoking Close when finished.
//
// The ctx is only used for the spawn-time setup; it does NOT bind the
// subprocess's lifetime. The driver lives until Close() is called or the
// subprocess exits on its own. (We deliberately don't use exec.CommandContext
// because the typical caller is an HTTP handler whose context cancels at
// request end — but the session is meant to outlive the request.)
func Spawn(ctx context.Context, cfg Config) (*Driver, error) {
	if cfg.Model == "" {
		return nil, errors.New("Config.Model is required")
	}
	if cfg.Binary == "" {
		cfg.Binary = defaultBinary
	}

	args := []string{
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--model", cfg.Model,
	}
	if cfg.SessionID != "" {
		args = append(args, "--session-id", cfg.SessionID)
	}
	if cfg.Resume != "" {
		args = append(args, "--resume", cfg.Resume)
	}
	if cfg.MCPConfig != "" {
		args = append(args, "--mcp-config", cfg.MCPConfig)
	}
	if cfg.PermissionMode != "" {
		args = append(args, "--permission-mode", cfg.PermissionMode)
	}
	for _, d := range cfg.AddDirs {
		args = append(args, "--add-dir", d)
	}
	args = append(args, cfg.ExtraArgs...)

	_ = ctx // spawn-time only; subprocess outlives the caller's ctx
	cmd := exec.Command(cfg.Binary, args...)
	cmd.Dir = cfg.Cwd
	cmd.Env = append(os.Environ(), "CLAUDE_CODE_ENTRYPOINT=claude-serve")
	cmd.Env = append(cmd.Env, cfg.Env...)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 1<<16), 1<<24) // up to 16MiB per line

	d := &Driver{
		cfg:     cfg,
		cmd:     cmd,
		stdin:   stdin,
		stdout:  stdout,
		stderr:  stderr,
		scanner: scanner,
		events:  make(chan Event, 64),
		done:    make(chan struct{}),
		pending: map[string]chan map[string]any{},
	}

	go d.readLoop()
	go d.drainStderr()

	return d, nil
}

func (d *Driver) readLoop() {
	defer close(d.events)
	defer close(d.done)
	for d.scanner.Scan() {
		line := d.scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			// Non-JSON line — skip but record to stderr buf for debugging.
			d.appendStderr([]byte("non-JSON stdout: "))
			d.appendStderr(line)
			d.appendStderr([]byte{'\n'})
			continue
		}
		t, _ := obj["type"].(string)
		if t == "control_response" {
			d.routeControlResponse(obj)
			continue
		}
		d.events <- Event{RawType: t, Raw: obj}
	}
	d.exitErr = d.cmd.Wait()
}

func (d *Driver) routeControlResponse(obj map[string]any) {
	resp, _ := obj["response"].(map[string]any)
	if resp == nil {
		return
	}
	id, _ := resp["request_id"].(string)
	if id == "" {
		return
	}
	d.pendingMu.Lock()
	ch, ok := d.pending[id]
	delete(d.pending, id)
	d.pendingMu.Unlock()
	if ok {
		ch <- resp
		close(ch)
	}
}

func (d *Driver) drainStderr() {
	buf := make([]byte, 4096)
	for {
		n, err := d.stderr.Read(buf)
		if n > 0 {
			d.appendStderr(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

func (d *Driver) appendStderr(p []byte) {
	d.stderrMu.Lock()
	defer d.stderrMu.Unlock()
	d.stderrBuf = append(d.stderrBuf, p...)
	if over := len(d.stderrBuf) - stderrCap; over > 0 {
		d.stderrBuf = d.stderrBuf[over:]
	}
	// Re-slicing keeps len bounded but cap grows unbounded over time —
	// the underlying array is held by the slice header. Reallocate
	// when cap drifts well above the cap target.
	if cap(d.stderrBuf) > 4*stderrCap {
		fresh := make([]byte, len(d.stderrBuf), stderrCap)
		copy(fresh, d.stderrBuf)
		d.stderrBuf = fresh
	}
}

// Events returns the channel of all non-control events from stdout. The
// channel is closed when the subprocess exits.
func (d *Driver) Events() <-chan Event { return d.events }

// Stderr returns the captured stderr ring contents.
func (d *Driver) Stderr() string {
	d.stderrMu.Lock()
	defer d.stderrMu.Unlock()
	return string(d.stderrBuf)
}

// SendUserMessage writes a single user-text turn to claude's stdin.
func (d *Driver) SendUserMessage(text string) error {
	msg := map[string]any{
		"type": "user",
		"message": map[string]any{
			"role": "user",
			"content": []map[string]any{
				{"type": "text", "text": text},
			},
		},
		"parent_tool_use_id": nil,
		"session_id":         "",
	}
	return d.writeJSON(msg)
}

// Interrupt sends a control_request{subtype:"interrupt"} and waits for its
// matching control_response (or the provided context to expire).
func (d *Driver) Interrupt(ctx context.Context) (map[string]any, error) {
	return d.control(ctx, map[string]any{"subtype": "interrupt"})
}

// SetModel sends a control_request{subtype:"set_model"}.
func (d *Driver) SetModel(ctx context.Context, model string) (map[string]any, error) {
	return d.control(ctx, map[string]any{"subtype": "set_model", "model": model})
}

// SetPermissionMode sends a control_request{subtype:"set_permission_mode"}.
func (d *Driver) SetPermissionMode(ctx context.Context, mode string) (map[string]any, error) {
	return d.control(ctx, map[string]any{"subtype": "set_permission_mode", "mode": mode})
}

func (d *Driver) control(ctx context.Context, req map[string]any) (map[string]any, error) {
	id := uuid.NewString()
	ch := make(chan map[string]any, 1)
	d.pendingMu.Lock()
	d.pending[id] = ch
	d.pendingMu.Unlock()

	msg := map[string]any{
		"request_id": id,
		"type":       "control_request",
		"request":    req,
	}
	if err := d.writeJSON(msg); err != nil {
		d.pendingMu.Lock()
		delete(d.pending, id)
		d.pendingMu.Unlock()
		return nil, err
	}
	select {
	case resp := <-ch:
		return resp, nil
	case <-ctx.Done():
		d.pendingMu.Lock()
		delete(d.pending, id)
		d.pendingMu.Unlock()
		return nil, ctx.Err()
	case <-d.done:
		return nil, fmt.Errorf("driver exited before control_response: %w", d.exitErr)
	}
}

func (d *Driver) writeJSON(obj map[string]any) error {
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	if d.stdin == nil {
		return errors.New("stdin closed")
	}
	_, err = d.stdin.Write(b)
	return err
}

// Close terminates the subprocess. Closes stdin first (clean shutdown);
// SIGKILLs after grace if the process does not exit.
func (d *Driver) Close() error {
	var err error
	d.closeOnce.Do(func() {
		d.writeMu.Lock()
		if d.stdin != nil {
			d.stdin.Close()
			d.stdin = nil
		}
		d.writeMu.Unlock()

		select {
		case <-d.done:
		case <-time.After(5 * time.Second):
			if d.cmd.Process != nil {
				_ = d.cmd.Process.Kill()
			}
			<-d.done
		}
		err = d.exitErr
	})
	return err
}

// ExtractText walks a parsed event and returns concatenated text content from
// any "text" or "text_delta" leaf objects. Best-effort, schema-agnostic.
func ExtractText(evt Event) string {
	var b []byte
	walk(evt.Raw, &b)
	return string(b)
}

func walk(o any, b *[]byte) {
	switch v := o.(type) {
	case map[string]any:
		if t, _ := v["type"].(string); t == "text" || t == "text_delta" {
			if s, ok := v["text"].(string); ok {
				*b = append(*b, s...)
			}
		}
		for _, val := range v {
			walk(val, b)
		}
	case []any:
		for _, item := range v {
			walk(item, b)
		}
	}
}
