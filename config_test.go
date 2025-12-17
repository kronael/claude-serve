// Unit tests for configuration loading.

package main

import (
	"os"
	"testing"
	"time"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()

	if cfg.Address != "127.0.0.1:11435" {
		t.Errorf("expected address 127.0.0.1:11435, got %s", cfg.Address)
	}

	if cfg.ClaudePath != "claude" {
		t.Errorf("expected claude path 'claude', got %s", cfg.ClaudePath)
	}

	if cfg.Timeout != 5*time.Minute {
		t.Errorf("expected timeout 5m, got %v", cfg.Timeout)
	}
}

func TestLoadConfigFromEnv(t *testing.T) {
	// Save and restore env
	orig := map[string]string{
		"ADDRESS":            os.Getenv("ADDRESS"),
		"CLAUDE_PATH":        os.Getenv("CLAUDE_PATH"),
		"CLAUDE_TIMEOUT":     os.Getenv("CLAUDE_TIMEOUT"),
		"CLAUDE_WORKING_DIR": os.Getenv("CLAUDE_WORKING_DIR"),
	}
	defer func() {
		for k, v := range orig {
			if v == "" {
				os.Unsetenv(k)
			} else {
				os.Setenv(k, v)
			}
		}
	}()

	os.Setenv("ADDRESS", "0.0.0.0:8080")
	os.Setenv("CLAUDE_PATH", "/usr/local/bin/claude")
	os.Setenv("CLAUDE_TIMEOUT", "10m")
	os.Setenv("CLAUDE_WORKING_DIR", "/home/user")

	cfg := LoadConfigFromEnv()

	if cfg.Address != "0.0.0.0:8080" {
		t.Errorf("expected address 0.0.0.0:8080, got %s", cfg.Address)
	}

	if cfg.ClaudePath != "/usr/local/bin/claude" {
		t.Errorf("expected claude path /usr/local/bin/claude, got %s", cfg.ClaudePath)
	}

	if cfg.Timeout != 10*time.Minute {
		t.Errorf("expected timeout 10m, got %v", cfg.Timeout)
	}

	if cfg.WorkingDir != "/home/user" {
		t.Errorf("expected working dir /home/user, got %s", cfg.WorkingDir)
	}
}
