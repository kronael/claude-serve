package main

import (
	"os"
	"time"
)

type Config struct {
	Address    string
	ClaudePath string
	Timeout    time.Duration
	WorkingDir string
	JWTSecret  string
}

func LoadConfigFromEnv() *Config {
	cfg := &Config{
		Address:    "127.0.0.1:11435",
		ClaudePath: "claude",
		Timeout:    5 * time.Minute,
		WorkingDir: "/tmp",
	}
	if v := os.Getenv("ADDRESS"); v != "" {
		cfg.Address = v
	}
	if v := os.Getenv("CLAUDE_PATH"); v != "" {
		cfg.ClaudePath = v
	}
	if v := os.Getenv("CLAUDE_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			cfg.Timeout = d
		}
	}
	if v := os.Getenv("CLAUDE_WORKING_DIR"); v != "" {
		cfg.WorkingDir = v
	}
	cfg.JWTSecret = os.Getenv("JWT_SECRET")
	return cfg
}
