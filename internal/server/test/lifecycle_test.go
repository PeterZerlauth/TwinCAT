package server_test

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
	"github.com/PeterZerlauth/TwinCAT/internal/router"
)

// TestStartWithRouterLifecycle runs the facade.
func TestStartWithRouterLifecycle(t *testing.T) {
	r := router.NewRouterWithNetId(ads.NetId{0x0A, 0x0B, 0x0C, 0x0D}, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { r.Stop() })

	s := testServer(t)
	s.Stop() // stale stop before any Start: consumed at Start entry

	done := make(chan error, 1)
	go func() { done <- s.StartWithRouter(r.Address()) }()

	// Registration flips the state to RUN; poll for it.
	deadline := time.Now().Add(5 * time.Second)
	for s.State().AdsState != ads.StateRun {
		if time.Now().After(deadline) {
			t.Fatal("server never registered")
		}
		time.Sleep(time.Millisecond)
	}

	s.Stop()
	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Start after Stop = %v, want an error wrapping net.ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after Stop")
	}
}

// TestStartStoppedDuringDial: Stop during dial.
func TestStartStoppedDuringDial(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accepted <- c
		}
	}()

	s := testServer(t)
	done := make(chan error, 1)
	go func() { done <- s.StartWithRouter(ln.Addr().String()) }()

	// The dial has landed; Stop now.
	peer := <-accepted
	defer peer.Close()
	s.Stop()

	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Start after Stop = %v, want an error wrapping net.ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after Stop")
	}
}

// TestStartRouterDown fails fast with no router.
func TestStartRouterDown(t *testing.T) {
	// A port that is definitely closed.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := ln.Addr().String()
	ln.Close()

	s := testServer(t)
	start := time.Now()
	err = s.StartWithRouter(deadAddr)
	if err == nil {
		t.Fatal("StartWithRouter succeeded against a dead router")
	}
	if !strings.Contains(err.Error(), deadAddr) {
		t.Errorf("error %q does not name the router address", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("StartWithRouter took %v to fail against a dead router (want fast)", elapsed)
	}
}

// TestStartOnDefaultRouterPort exercises Start's
// hardcoded default router address. It skips when
// port 48898 is already taken.
func TestStartOnDefaultRouterPort(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:48898")
	if err != nil {
		t.Skipf("port 48898 occupied: %v", err)
	}
	_ = probe.Close()

	r := router.NewRouterWithNetId(ads.NetId{0x0A, 0x0B, 0x0C, 0x0E}, "127.0.0.1:48898")
	if err := r.Start(); err != nil {
		t.Skipf("router bind on 48898: %v", err)
	}
	t.Cleanup(func() { r.Stop() })

	s := testServer(t)
	done := make(chan error, 1)
	go func() { done <- s.Start() }()

	deadline := time.Now().Add(5 * time.Second)
	for s.State().AdsState != ads.StateRun {
		if time.Now().After(deadline) {
			t.Fatal("server never registered on the default port")
		}
		time.Sleep(time.Millisecond)
	}

	s.Stop()
	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Start after Stop = %v, want an error wrapping net.ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after Stop")
	}
}
