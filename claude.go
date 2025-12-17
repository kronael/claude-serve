package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

type ClaudeRunner struct {
	cfg *Config
}

func NewClaudeRunner(cfg *Config) *ClaudeRunner {
	return &ClaudeRunner{cfg: cfg}
}

func (c *ClaudeRunner) Run(ctx context.Context, prompt string) (string, error) {
	dir, err := c.createTempDir()
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	cmd := c.buildCmd(ctx, prompt, dir)
	output, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return "", &ClaudeError{
				Message: string(exitErr.Stderr),
				Code:    exitErr.ExitCode(),
			}
		}
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

func (c *ClaudeRunner) Stream(ctx context.Context, prompt string) (io.ReadCloser, error) {
	dir, err := c.createTempDir()
	if err != nil {
		return nil, err
	}

	cmd := c.buildCmd(ctx, prompt, dir)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		stdout.Close()
		os.RemoveAll(dir)
		return nil, err
	}

	return &cmdReader{
		ReadCloser: stdout,
		cmd:        cmd,
		tempDir:    dir,
	}, nil
}

func (c *ClaudeRunner) createTempDir() (string, error) {
	base := c.cfg.WorkingDir
	if base == "" {
		base = os.TempDir()
	}
	return os.MkdirTemp(base, "claude-")
}

func (c *ClaudeRunner) buildCmd(ctx context.Context, prompt, dir string) *exec.Cmd {
	args := []string{
		"--print",
		"-p", prompt,
	}

	cmd := exec.CommandContext(ctx, c.cfg.ClaudePath, args...)
	cmd.Dir = dir

	return cmd
}

type cmdReader struct {
	io.ReadCloser
	cmd     *exec.Cmd
	tempDir string
}

func (r *cmdReader) Close() error {
	closeErr := r.ReadCloser.Close()
	waitErr := r.cmd.Wait()
	os.RemoveAll(r.tempDir)
	if waitErr != nil {
		return waitErr
	}
	return closeErr
}

type ClaudeError struct {
	Message string
	Code    int
}

func (e *ClaudeError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("claude exited with code %d", e.Code)
}
