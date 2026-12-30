//go:build !windows

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestServiceStubsReject: off Windows every service
// operation explains the platform split.
func TestServiceStubsReject(t *testing.T) {
	ops := []struct {
		name string
		fn   func() error
	}{
		{"uninstall", serviceUninstall},
		{"start", serviceStart},
		{"stop", serviceStop},
		{"status", serviceStatus},
	}
	for _, o := range ops {
		if err := o.fn(); !errors.Is(err, errNoService) {
			t.Errorf("%s: err = %v, want errNoService", o.name, err)
		}
	}
	var cfg *explicitString
	if err := serviceRun(cfg, 0, false); !errors.Is(err, errNoService) {
		t.Errorf("run: err = %v, want errNoService", err)
	}
	if err := serviceInstall(cfg); !errors.Is(err, errNoService) {
		t.Errorf("install: err = %v, want errNoService", err)
	}
}

// TestHandleServiceOpDispatch: a requested operation runs
// (and reports its error); no flags means no operation.
func TestHandleServiceOpDispatch(t *testing.T) {
	ran, err := handleServiceOp(&explicitString{}, 0, false, serviceOps{})
	if ran || err != nil {
		t.Fatalf("no flags: ran=%v err=%v", ran, err)
	}
	ran, err = handleServiceOp(&explicitString{}, 0, false, serviceOps{status: true})
	if !ran || !errors.Is(err, errNoService) {
		t.Fatalf("status flag: ran=%v err=%v", ran, err)
	}
	// An explicitly named config must exist at install time.
	ran, err = handleServiceOp(&explicitString{val: "/nonexistent/x.json", visited: true},
		0, false, serviceOps{install: true})
	if !ran || err == nil || errors.Is(err, errNoService) {
		t.Fatalf("install with missing config: ran=%v err=%v", ran, err)
	}
}

// TestResolveServiceConfigPath: an explicit -config value
// becomes absolute; otherwise the config sits next to the exe.
func TestResolveServiceConfigPath(t *testing.T) {
	abs := resolveServiceConfigPath(&explicitString{val: "rel.json", visited: true})
	if want, _ := filepath.Abs("rel.json"); abs != want {
		t.Errorf("explicit: got %q, want %q", abs, want)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	got := resolveServiceConfigPath(&explicitString{})
	if want := filepath.Join(filepath.Dir(exe), "config.json"); got != want {
		t.Errorf("default: got %q, want %q", got, want)
	}
}

// TestEnsureConfigCreatesDefault: a missing config file is
// written with the zero-config defaults; an existing one stays.
func TestEnsureConfigCreatesDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "config.json")
	p := &serviceProgram{configPath: path}
	got, err := p.ensureConfig()
	if err != nil || got != path {
		t.Fatalf("ensureConfig = %q, %v", got, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != defaultServiceConfig {
		t.Errorf("written config = %q", data)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("written config is not valid JSON: %v", err)
	}
	// A second run keeps the existing file untouched.
	if err := os.WriteFile(path, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ensureConfig(); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if string(data) != "keep" {
		t.Errorf("existing config was overwritten: %q", data)
	}
}

// TestServiceConfigShape: the service definition carries
// the embedded run arguments and the restart options.
func TestServiceConfigShape(t *testing.T) {
	c := serviceConfig("/opt/ads/config.json")
	if c.Name != serviceName || c.DisplayName != "ADS Router (TwinCAT ADS)" {
		t.Errorf("names: %q / %q", c.Name, c.DisplayName)
	}
	want := []string{"-service", "-config", "/opt/ads/config.json"}
	if len(c.Arguments) != len(want) {
		t.Fatalf("Arguments = %v", c.Arguments)
	}
	for i := range want {
		if c.Arguments[i] != want[i] {
			t.Errorf("Arguments[%d] = %q, want %q", i, c.Arguments[i], want[i])
		}
	}
	if c.Option["StartType"] != "automatic" || c.Option["OnFailure"] != "restart" {
		t.Errorf("Option = %v", c.Option)
	}
}
