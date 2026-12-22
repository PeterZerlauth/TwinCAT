package server

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
	"github.com/PeterZerlauth/Beckhoff/router"
)

// TestStartWithRouterLifecycle runs the S7 facade against an in-process
// router: Start registers (the state flips CONFIG → RUN) and serves, Stop
// closes the router conn and Start returns an error wrapping
// net.ErrClosed. A Stop before any Start is consumed by the Start that
// follows (the restart case), so it must not break the run.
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

// TestStartStoppedDuringDial covers the signal-before-dial race: Stop
// lands while Start is dialing (or between the dial and the serve phase).
// Either interleaving must end Start with an error wrapping
// net.ErrClosed — never serve into a stopped lifecycle, never leak the
// conn. The fake router accepts the TCP conn but never answers, so the
// only thing that can end Start is the Stop.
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

	// The dial has landed (kernel-accepted); Stop now — whichever side
	// of Start's post-dial stopped check it falls on, the outcome must
	// be net.ErrClosed.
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

// TestStartRouterDown verifies the startup no-hang guarantee at the
// package level: with no router listening, StartWithRouter fails fast
// with an error naming the router address (the dialTimeout bound).
func TestStartRouterDown(t *testing.T) {
	// A port that is definitely closed: listen, note the port, close.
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
