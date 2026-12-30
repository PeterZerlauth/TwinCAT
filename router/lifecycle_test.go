package router

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestRouterGetName checks the Name and ListenAddress
// getters of a programmatically built router.
func TestRouterGetName(t *testing.T) {
	r := NewRouterWithNetId(ads.NetId{1, 2, 3, 4}, "127.0.0.1:0")
	if r.Name() != "" {
		t.Errorf("Name() = %q, want empty", r.Name())
	}
	if r.ListenAddress() != "127.0.0.1:0" {
		t.Errorf("ListenAddress() = %q", r.ListenAddress())
	}
}

// TestNewRouterZeroConfig: a missing config file falls
// back to defaults instead of failing.
func TestNewRouterZeroConfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-config.json")
	r, err := NewRouter(missing)
	if err != nil {
		t.Fatalf("NewRouter(missing): %v", err)
	}
	host, _ := os.Hostname()
	if r.Name() != host {
		t.Errorf("Name() = %q, want hostname %q", r.Name(), host)
	}
	if r.ListenAddress() != ":48898" {
		t.Errorf("ListenAddress() = %q, want :48898", r.ListenAddress())
	}
	if r.NetId() != (ads.NetId{}) {
		t.Errorf("NetId() = %v, want zero (derived at Start)", r.NetId())
	}
}

// TestNewRouterSparseConfig: a config without Name gets
// the hostname default; explicit values are kept.
func TestNewRouterSparseConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"AmsRouter":{"TcpPort":12345}}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := NewRouter(path)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	host, _ := os.Hostname()
	if r.Name() != host {
		t.Errorf("Name() = %q, want hostname %q", r.Name(), host)
	}
	if r.ListenAddress() != ":12345" {
		t.Errorf("ListenAddress() = %q, want :12345", r.ListenAddress())
	}
}

// TestRouterZeroNetIdDerivesAtStart: a zero NetId is
// derived from the host when Start binds.
func TestRouterZeroNetIdDerivesAtStart(t *testing.T) {
	if _, err := deriveNetId(); err != nil {
		t.Skipf("no non-loopback IPv4 interface: %v", err)
	}
	r := NewRouterWithNetId(ads.NetId{}, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = r.Stop() }()
	if r.NetId() == (ads.NetId{}) {
		t.Fatal("NetId still zero after Start")
	}
}

// TestRouterFromConfigName loads a config file and
// checks the getters against the parsed values.
func TestRouterFromConfigName(t *testing.T) {
	cfg := `{"AmsRouter":{"Name":"TestRouter","NetId":"192.168.77.1.1.1"}}`
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := NewRouter(path)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	if r.Name() != "TestRouter" {
		t.Errorf("Name() = %q, want TestRouter", r.Name())
	}
	if r.ListenAddress() != ":48898" {
		t.Errorf("ListenAddress() = %q, want :48898", r.ListenAddress())
	}
}

// TestRouterRunBindsAndStop: Run binds and serves in
// the calling goroutine; Stop ends it cleanly.
func TestRouterRunBindsAndStop(t *testing.T) {
	r := NewRouterWithNetId(ads.NetId{10, 0, 0, 1}, "127.0.0.1:0")
	done := make(chan error, 1)
	go func() { done <- r.Run() }()

	deadline := time.Now().Add(5 * time.Second)
	for r.Address() == "" {
		if time.Now().After(deadline) {
			t.Fatal("Run never bound")
		}
		time.Sleep(time.Millisecond)
	}
	if err := r.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v, want nil after Stop", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after Stop")
	}
}

// TestRouterRunJoinsRunning covers Run's
// already-serving path through Wait.
func TestRouterRunJoinsRunning(t *testing.T) {
	r := NewRouterWithNetId(ads.NetId{10, 0, 0, 2}, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- r.Run() }()
	time.Sleep(50 * time.Millisecond) // let Run reach Wait
	r.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after Stop")
	}
}

// TestRouterWait checks Wait before Start and after
// the serve phase has ended.
func TestRouterWait(t *testing.T) {
	r := NewRouterWithNetId(ads.NetId{10, 0, 0, 3}, "127.0.0.1:0")
	r.Wait() // not serving yet: returns at once

	if err := r.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waited := make(chan struct{})
	go func() { r.Wait(); close(waited) }()
	select {
	case <-waited:
		t.Fatal("Wait returned while serving")
	case <-time.After(50 * time.Millisecond):
	}
	r.Stop()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("Wait did not return after Stop")
	}
}
