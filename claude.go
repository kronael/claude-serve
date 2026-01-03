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
	SystemPrompt    string
}

func (runner *ClaudeRunner) Run(ctx context.Context, prompt string, opts *RunOptions) (string, error) {
	dir, err := runner.tempDir()
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	cmd := runner.cmd(ctx, prompt, dir, opts, false)
	out, err := cmd.Output()
	if exitErr, ok := err.(*exec.ExitError); ok {
		return "", &ClaudeError{string(exitErr.Stderr), exitErr.ExitCode()}
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (runner *ClaudeRunner) Stream(ctx context.Context, prompt string, opts *RunOptions) (io.ReadCloser, error) {
	dir, err := runner.tempDir()
	if err != nil {
		return nil, err
	}
	cmd := runner.cmd(ctx, prompt, dir, opts, false)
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

func (runner *ClaudeRunner) StreamJSON(ctx context.Context, prompt string, opts *RunOptions) (io.ReadCloser, error) {
	dir, err := runner.tempDir()
	if err != nil {
		return nil, err
	}
	cmd := runner.cmd(ctx, prompt, dir, opts, true)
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

func (runner *ClaudeRunner) tempDir() (string, error) {
	base := runner.cfg.WorkingDir
	if base == "" {
		base = os.TempDir()
	}
	return os.MkdirTemp(base, "claude-")
}

func (runner *ClaudeRunner) cmd(ctx context.Context, prompt, dir string, opts *RunOptions, streamJSON bool) *exec.Cmd {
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
		if opts.SystemPrompt != "" {
			args = append(args, "--system-prompt", opts.SystemPrompt)
		}
	}
	cmd := exec.CommandContext(ctx, runner.cfg.ClaudePath, args...)
	cmd.Dir = dir
	return cmd
}

type cmdReader struct {
	io.ReadCloser
	cmd *exec.Cmd
	dir string
}

func (reader *cmdReader) Close() error {
	reader.ReadCloser.Close()
	err := reader.cmd.Wait()
	os.RemoveAll(reader.dir)
	return err
}

type ClaudeError struct {
	Msg  string
	Code int
}

func (err *ClaudeError) Error() string {
	if err.Msg != "" {
		return err.Msg
	}
	return fmt.Sprintf("claude exited with code %d", err.Code)
}
