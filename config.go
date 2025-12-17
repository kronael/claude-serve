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
}

func DefaultConfig() *Config {
	return &Config{
		Address:    "127.0.0.1:11435",
		ClaudePath: "claude",
		Timeout:    5 * time.Minute,
		WorkingDir: "/tmp",
	}
}

func LoadConfigFromEnv() *Config {
	cfg := DefaultConfig()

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

	return cfg
}
