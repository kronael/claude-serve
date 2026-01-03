// Unit tests for configuration loading.
//
// Test cases:
//   - LoadConfigFromEnv returns defaults when env is empty
//   - LoadConfigFromEnv reads ADDRESS env var
//   - LoadConfigFromEnv reads CLAUDE_PATH env var
//   - LoadConfigFromEnv reads CLAUDE_TIMEOUT env var
//   - LoadConfigFromEnv reads CLAUDE_WORKING_DIR env var
//   - LoadConfigFromEnv reads JWT_SECRET env var
//   - LoadConfigFromEnv ignores invalid CLAUDE_TIMEOUT, keeps default

package main

import (
	"os"
	"testing"
	"time"
)

func TestLoadConfigFromEnv_Defaults(t *testing.T) {
	// Save and restore env
	keys := []string{"ADDRESS", "CLAUDE_PATH", "CLAUDE_TIMEOUT", "CLAUDE_WORKING_DIR", "JWT_SECRET"}
	orig := make(map[string]string)
	for _, k := range keys {
		orig[k] = os.Getenv(k)
		os.Unsetenv(k)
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

	cfg := LoadConfigFromEnv()

	if cfg.Address != "127.0.0.1:11435" {
		t.Errorf("expected address 127.0.0.1:11435, got %s", cfg.Address)
	}
	if cfg.ClaudePath != "claude" {
		t.Errorf("expected claude path 'claude', got %s", cfg.ClaudePath)
	}
	if cfg.Timeout != 5*time.Minute {
		t.Errorf("expected timeout 5m, got %v", cfg.Timeout)
	}
	if cfg.WorkingDir != "/tmp" {
		t.Errorf("expected working dir /tmp, got %s", cfg.WorkingDir)
	}
	if cfg.JWTSecret != "" {
		t.Errorf("expected empty JWT secret, got %s", cfg.JWTSecret)
	}
}

func TestLoadConfigFromEnv(t *testing.T) {
	// Save and restore env
	orig := map[string]string{
		"ADDRESS":            os.Getenv("ADDRESS"),
		"CLAUDE_PATH":        os.Getenv("CLAUDE_PATH"),
		"CLAUDE_TIMEOUT":     os.Getenv("CLAUDE_TIMEOUT"),
		"CLAUDE_WORKING_DIR": os.Getenv("CLAUDE_WORKING_DIR"),
		"JWT_SECRET":         os.Getenv("JWT_SECRET"),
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
	os.Setenv("JWT_SECRET", "test-secret-key")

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
	if cfg.JWTSecret != "test-secret-key" {
		t.Errorf("expected JWT secret test-secret-key, got %s", cfg.JWTSecret)
	}
}

func TestLoadConfigFromEnv_InvalidTimeout(t *testing.T) {
	orig := os.Getenv("CLAUDE_TIMEOUT")
	defer func() {
		if orig == "" {
			os.Unsetenv("CLAUDE_TIMEOUT")
		} else {
			os.Setenv("CLAUDE_TIMEOUT", orig)
		}
	}()

	os.Setenv("CLAUDE_TIMEOUT", "invalid")

	cfg := LoadConfigFromEnv()

	if cfg.Timeout != 5*time.Minute {
		t.Errorf("expected default timeout 5m, got %v", cfg.Timeout)
	}
}
