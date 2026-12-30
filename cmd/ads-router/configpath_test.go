package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/router"
)

// TestDefaultConfigPathCwdWins: ./config.json in the
// working directory beats the per-user XDG config.
func TestDefaultConfigPathCwdWins(t *testing.T) {
	cwd := t.TempDir()
	xdg := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if err := os.WriteFile(filepath.Join(cwd, "config.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := defaultConfigPath(); got != "config.json" {
		t.Fatalf("defaultConfigPath() = %q, want config.json", got)
	}
	if _, err := os.Stat(filepath.Join(xdg, userConfigDirName, "config.json")); err == nil {
		t.Fatal("XDG config created despite CWD config.json")
	}
}

// TestDefaultConfigPathCreatesXdg: no CWD config means the
// XDG file is created with defaults and returned.
func TestDefaultConfigPathCreatesXdg(t *testing.T) {
	cwd := t.TempDir()
	xdg := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	want := filepath.Join(xdg, userConfigDirName, "config.json")
	if got := defaultConfigPath(); got != want {
		t.Fatalf("defaultConfigPath() = %q, want %q", got, want)
	}
	data, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("read created config: %v", err)
	}
	if string(data) != defaultConfigJSON {
		t.Fatalf("created config = %q, want %q", data, defaultConfigJSON)
	}
}

// TestDefaultConfigPathKeepsExistingXdg: an existing XDG
// config is returned as-is and never overwritten.
func TestDefaultConfigPathKeepsExistingXdg(t *testing.T) {
	cwd := t.TempDir()
	xdg := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	want := filepath.Join(xdg, userConfigDirName, "config.json")
	if err := os.MkdirAll(filepath.Dir(want), 0o755); err != nil {
		t.Fatal(err)
	}
	const custom = "{\"AmsRouter\":{\"Name\":\"kept\"}}\n"
	if err := os.WriteFile(want, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := defaultConfigPath(); got != want {
		t.Fatalf("defaultConfigPath() = %q, want %q", got, want)
	}
	data, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != custom {
		t.Fatalf("existing config overwritten: %q", data)
	}
}

// TestDefaultConfigPathHomeFallback: with XDG_CONFIG_HOME
// empty, the config lives under $HOME/.config.
func TestDefaultConfigPathHomeFallback(t *testing.T) {
	cwd := t.TempDir()
	home := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)
	want := filepath.Join(home, ".config", userConfigDirName, "config.json")
	if got := defaultConfigPath(); got != want {
		t.Fatalf("defaultConfigPath() = %q, want %q", got, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("config not created under HOME: %v", err)
	}
}

// TestDefaultConfigPathNoHomeFallsBack: with neither
// XDG_CONFIG_HOME nor HOME set, it returns the zero-config name.
func TestDefaultConfigPathNoHomeFallsBack(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	if got := defaultConfigPath(); got != "config.json" {
		t.Fatalf("defaultConfigPath() = %q, want config.json", got)
	}
}

// TestDefaultConfigPathWriteFails: an unusable config dir
// (a file blocks MkdirAll) falls back to the zero-config name.
func TestDefaultConfigPathWriteFails(t *testing.T) {
	cwd := t.TempDir()
	xdg := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if err := os.WriteFile(filepath.Join(xdg, userConfigDirName), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := defaultConfigPath(); got != "config.json" {
		t.Fatalf("defaultConfigPath() = %q, want config.json", got)
	}
}

// TestDefaultConfigJSONValid: the generated default must
// parse and carry identity, ports, logging, no routes.
func TestDefaultConfigJSONValid(t *testing.T) {
	cfg, err := router.ParseConfig([]byte(defaultConfigJSON))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.AmsRouter.Name != "LocalSystem" {
		t.Errorf("Name = %q, want LocalSystem", cfg.AmsRouter.Name)
	}
	if cfg.AmsRouter.NetId != "192.168.1.20.1.1" {
		t.Errorf("NetId = %q, want 192.168.1.20.1.1", cfg.AmsRouter.NetId)
	}
	if cfg.AmsRouter.TcpPort != 48898 || cfg.AmsRouter.UdpPort != 48899 {
		t.Errorf("ports = %d/%d, want 48898/48899",
			cfg.AmsRouter.TcpPort, cfg.AmsRouter.UdpPort)
	}
	if cfg.AmsRouter.Logging.Level != "Information" {
		t.Errorf("Logging.Level = %q, want Information", cfg.AmsRouter.Logging.Level)
	}
	if len(cfg.AmsRouter.RemoteConnections) != 0 {
		t.Errorf("routes = %d, want 0", len(cfg.AmsRouter.RemoteConnections))
	}
}
