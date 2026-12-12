// Package config stores user preferences between sessions.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config holds persisted settings.
type Config struct {
	Model  string `json:"model,omitempty"`
	Host   string `json:"host,omitempty"`
	NumCtx int    `json:"num_ctx,omitempty"`
}

// Path returns the config file location (~/.config/qubike/config.json on Linux).
func Path() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "qubike", "config.json")
}

// Load reads the config; a missing file yields an empty config.
func Load() Config {
	var c Config
	data, err := os.ReadFile(Path())
	if err == nil {
		_ = json.Unmarshal(data, &c)
	}
	return c
}

// Save writes the config.
func Save(c Config) error {
	p := Path()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(p, data, 0o644)
}
