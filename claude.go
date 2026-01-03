package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

type ClaudeRunner struct{ cfg *Config }

func NewClaudeRunner(cfg *Config) *ClaudeRunner { return &ClaudeRunner{cfg} }

type RunOptions struct {
	Tools           string
	AllowedTools    string
	DisallowedTools string
	PermissionMode  string
}

func (c *ClaudeRunner) Run(ctx context.Context, prompt string, opts *RunOptions) (string, error) {
	dir, err := c.tempDir()
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	cmd := c.cmd(ctx, prompt, dir, opts, false)
	out, err := cmd.Output()
	if e, ok := err.(*exec.ExitError); ok {
		return "", &ClaudeError{string(e.Stderr), e.ExitCode()}
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (c *ClaudeRunner) Stream(ctx context.Context, prompt string, opts *RunOptions) (io.ReadCloser, error) {
	dir, err := c.tempDir()
	if err != nil {
		return nil, err
	}
	cmd := c.cmd(ctx, prompt, dir, opts, false)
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
	return &cmdReader{stdout, cmd, dir}, nil
}

func (c *ClaudeRunner) StreamJSON(ctx context.Context, prompt string, opts *RunOptions) (io.ReadCloser, error) {
	dir, err := c.tempDir()
	if err != nil {
		return nil, err
	}
	cmd := c.cmd(ctx, prompt, dir, opts, true)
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
	return &cmdReader{stdout, cmd, dir}, nil
}

func (c *ClaudeRunner) tempDir() (string, error) {
	base := c.cfg.WorkingDir
	if base == "" {
		base = os.TempDir()
	}
	return os.MkdirTemp(base, "claude-")
}

func (c *ClaudeRunner) cmd(ctx context.Context, prompt, dir string, opts *RunOptions, streamJSON bool) *exec.Cmd {
	args := []string{"--print", "-p", prompt}
	if streamJSON {
		args = append(args, "--output-format", "stream-json", "--verbose")
	}
	if opts != nil {
		if opts.Tools != "" {
			args = append(args, "--tools", opts.Tools)
		}
		if opts.AllowedTools != "" {
			args = append(args, "--allowed-tools", opts.AllowedTools)
		}
		if opts.DisallowedTools != "" {
			args = append(args, "--disallowed-tools", opts.DisallowedTools)
		}
		if opts.PermissionMode != "" {
			args = append(args, "--permission-mode", opts.PermissionMode)
		}
	}
	cmd := exec.CommandContext(ctx, c.cfg.ClaudePath, args...)
	cmd.Dir = dir
	return cmd
}

type cmdReader struct {
	io.ReadCloser
	cmd *exec.Cmd
	dir string
}

func (r *cmdReader) Close() error {
	r.ReadCloser.Close()
	err := r.cmd.Wait()
	os.RemoveAll(r.dir)
	return err
}

type ClaudeError struct {
	Msg  string
	Code int
}

func (e *ClaudeError) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return fmt.Sprintf("claude exited with code %d", e.Code)
}
