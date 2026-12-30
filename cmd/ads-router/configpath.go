package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// userConfigDirName is the router's folder under the OS
// user config directory (XDG on Linux, %AppData% on Win).
const userConfigDirName = "ads-router"

// defaultConfigPath picks the config file when -config is
// not given: ./config.json when present, else the per-user
// config dir, creating a default config there when missing.
// With no usable location it returns the zero-config name.
func defaultConfigPath() string {
	if _, err := os.Stat("config.json"); err == nil {
		return "config.json"
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "config.json"
	}
	p := filepath.Join(dir, userConfigDirName, "config.json")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if err := writeDefaultConfig(p); err != nil {
		fmt.Fprintf(os.Stderr, "ads-router: warning: %v; running zero-config\n", err)
		return "config.json"
	}
	fmt.Printf("ads-router: no config file found; default config generated at %s\n", p)
	return p
}

// writeDefaultConfig creates p with zero-config defaults.
func writeDefaultConfig(p string) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	if err := os.WriteFile(p, []byte(defaultConfigJSON), 0o644); err != nil {
		return fmt.Errorf("write default config: %w", err)
	}
	return nil
}
