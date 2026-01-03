// Unit tests for ClaudeRunner and related types.
//
// Test cases:
//   - ClaudeError.Error() returns message when set
//   - ClaudeError.Error() returns exit code message when message is empty
//   - cmdReader.Close cleans up temp directory
//   - NewClaudeRunner stores config
//   - Run returns error when command doesn't exist
//   - Run returns ClaudeError with exit code when command fails
//   - Run passes RunOptions to command with correct flags
//   - Run with nil options does not add tool flags
//   - Stream returns error when command doesn't exist
//   - Stream returns reader that can read command output
//   - StreamJSON returns error when command doesn't exist
//   - StreamJSON returns reader that can read command output
//   - StreamJSON with options adds stream-json format and tool flags

package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestClaudeError_WithMessage(t *testing.T) {
	err := &ClaudeError{Msg: "command failed", Code: 1}
	if got := err.Error(); got != "command failed" {
		t.Errorf("expected 'command failed', got %q", got)
	}
}

func TestClaudeError_EmptyMessage(t *testing.T) {
	err := &ClaudeError{Msg: "", Code: 42}
	if got := err.Error(); got != "claude exited with code 42" {
		t.Errorf("expected 'claude exited with code 42', got %q", got)
	}
}

type testReadCloser struct{ closeErr error }

func (r *testReadCloser) Read(p []byte) (int, error) { return 0, io.EOF }
func (r *testReadCloser) Close() error               { return r.closeErr }

func TestCmdReader_Close_CleansTempDir(t *testing.T) {
	dir, err := os.MkdirTemp("", "claude-test-")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}

	cmd := exec.Command("true")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start command: %v", err)
	}

	reader := &cmdReader{
		ReadCloser: &testReadCloser{},
		cmd:        cmd,
		dir:        dir,
	}
	reader.Close()

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("temp dir should be removed after close")
		os.RemoveAll(dir)
	}
}

func TestNewClaudeRunner(t *testing.T) {
	cfg := &Config{ClaudePath: "/usr/bin/claude", WorkingDir: "/tmp"}
	runner := NewClaudeRunner(cfg)
	if runner == nil || runner.cfg != cfg {
		t.Error("expected config to be stored")
	}
}

func TestClaudeRunner_Run_NonExistentCommand(t *testing.T) {
	cfg := &Config{ClaudePath: "/nonexistent/path", WorkingDir: "/tmp"}
	runner := NewClaudeRunner(cfg)

	_, err := runner.Run(context.Background(), "test", nil)
	if err == nil {
		t.Error("expected error for non-existent command")
	}
	if _, ok := err.(*ClaudeError); ok {
		t.Error("expected non-ClaudeError for command start failure")
	}
}

func TestClaudeRunner_Run_ExitError(t *testing.T) {
	cfg := &Config{ClaudePath: "false", WorkingDir: "/tmp"}
	runner := NewClaudeRunner(cfg)

	_, err := runner.Run(context.Background(), "test", nil)
	if err == nil {
		t.Error("expected error for failed command")
	}
	claudeErr, ok := err.(*ClaudeError)
	if !ok {
		t.Fatalf("expected ClaudeError, got %T", err)
	}
	if claudeErr.Code != 1 {
		t.Errorf("expected exit code 1, got %d", claudeErr.Code)
	}
}

func TestClaudeRunner_Stream_NonExistentCommand(t *testing.T) {
	cfg := &Config{ClaudePath: "/nonexistent/path", WorkingDir: "/tmp"}
	runner := NewClaudeRunner(cfg)

	_, err := runner.Stream(context.Background(), "test", nil)
	if err == nil {
		t.Error("expected error for non-existent command")
	}
}

func TestClaudeRunner_Stream_Success(t *testing.T) {
	cfg := &Config{ClaudePath: "echo", WorkingDir: "/tmp"}
	runner := NewClaudeRunner(cfg)

	reader, err := runner.Stream(context.Background(), "hello", nil)
	if err != nil {
		t.Fatalf("Stream failed: %v", err)
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if len(data) == 0 {
		t.Error("expected non-empty output")
	}
}

func TestClaudeRunner_StreamJSON_NonExistentCommand(t *testing.T) {
	cfg := &Config{ClaudePath: "/nonexistent/path", WorkingDir: "/tmp"}
	runner := NewClaudeRunner(cfg)

	_, err := runner.StreamJSON(context.Background(), "test", nil)
	if err == nil {
		t.Error("expected error for non-existent command")
	}
}

func TestClaudeRunner_StreamJSON_Success(t *testing.T) {
	cfg := &Config{ClaudePath: "echo", WorkingDir: "/tmp"}
	runner := NewClaudeRunner(cfg)

	reader, err := runner.StreamJSON(context.Background(), "hello", nil)
	if err != nil {
		t.Fatalf("StreamJSON failed: %v", err)
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if len(data) == 0 {
		t.Error("expected non-empty output")
	}
}

func TestClaudeRunner_Run_WithOptions(t *testing.T) {
	// Use 'echo' as the command - it will just print its args
	cfg := &Config{ClaudePath: "echo", WorkingDir: "/tmp"}
	runner := NewClaudeRunner(cfg)

	opts := &RunOptions{
		Tools:           "all",
		AllowedTools:    "Read,Write",
		DisallowedTools: "Bash",
		PermissionMode:  "bypassPermissions",
	}

	out, err := runner.Run(context.Background(), "test", opts)
	if err != nil {
		t.Fatalf("Run with options failed: %v", err)
	}

	// echo prints all args, verify tool flags are present in output
	if !strings.Contains(out, "--tools all") {
		t.Errorf("expected --tools all in output, got: %s", out)
	}
	if !strings.Contains(out, "--allowed-tools Read,Write") {
		t.Errorf("expected --allowed-tools in output, got: %s", out)
	}
	if !strings.Contains(out, "--disallowed-tools Bash") {
		t.Errorf("expected --disallowed-tools in output, got: %s", out)
	}
	if !strings.Contains(out, "--permission-mode bypassPermissions") {
		t.Errorf("expected --permission-mode in output, got: %s", out)
	}
}

func TestClaudeRunner_StreamJSON_WithOptions(t *testing.T) {
	cfg := &Config{ClaudePath: "echo", WorkingDir: "/tmp"}
	runner := NewClaudeRunner(cfg)

	opts := &RunOptions{Tools: "mcp"}
	reader, err := runner.StreamJSON(context.Background(), "test", opts)
	if err != nil {
		t.Fatalf("StreamJSON with options failed: %v", err)
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}

	out := string(data)
	// StreamJSON adds --output-format stream-json --verbose
	if !strings.Contains(out, "--output-format stream-json") {
		t.Errorf("expected stream-json format in output, got: %s", out)
	}
	if !strings.Contains(out, "--tools mcp") {
		t.Errorf("expected --tools mcp in output, got: %s", out)
	}
}

func TestClaudeRunner_Run_NilOptions(t *testing.T) {
	cfg := &Config{ClaudePath: "echo", WorkingDir: "/tmp"}
	runner := NewClaudeRunner(cfg)

	out, err := runner.Run(context.Background(), "test", nil)
	if err != nil {
		t.Fatalf("Run with nil options failed: %v", err)
	}

	// Should not contain any tool flags
	if strings.Contains(out, "--tools") {
		t.Errorf("nil options should not add --tools flag, got: %s", out)
	}
}
