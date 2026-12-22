package router

import (
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestAddRouteGatewayMismatch pins the C++ behaviour (AmsRouter.cpp):
// re-adding an existing route with a different gateway is an error asking
// the caller to delete the old route first — not a silent re-point. The
// rejected add does not touch the refcount, and the same gateway can still
// be re-added (refs++ path).
func TestAddRouteGatewayMismatch(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 8)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()

	r := newTestRouter()
	t.Cleanup(func() { r.Stop() })

	if err := r.AddRoute(remoteNetId, ln.Addr().String()); err != nil {
		t.Fatalf("AddRoute: %v", err)
	}

	// A different gateway for the same NetId is rejected.
	err = r.AddRoute(remoteNetId, "127.0.0.1:1")
	if err == nil {
		t.Fatal("AddRoute with mismatched gateway: want error, got nil")
	}
	if !strings.Contains(err.Error(), "delete the old route first") {
		t.Fatalf("mismatch error = %q, want it to mention deleting the old route", err)
	}
	if r.RouteCount() != 1 {
		t.Fatalf("RouteCount = %d after rejected re-add, want 1", r.RouteCount())
	}

	// The rejected add did not increment the refcount: one DelRoute still
	// removes the route.
	if err := r.DelRoute(remoteNetId); err != nil {
		t.Fatalf("DelRoute: %v", err)
	}
	if r.RouteCount() != 0 {
		t.Fatalf("RouteCount = %d after DelRoute, want 0", r.RouteCount())
	}

	// The same gateway can be re-added; two adds then two deletes drain it.
	if err := r.AddRoute(remoteNetId, ln.Addr().String()); err != nil {
		t.Fatalf("AddRoute after mismatch: %v", err)
	}
	if err := r.AddRoute(remoteNetId, ln.Addr().String()); err != nil {
		t.Fatalf("second AddRoute with same gateway: %v", err)
	}
	if err := r.DelRoute(remoteNetId); err != nil {
		t.Fatalf("first DelRoute: %v", err)
	}
	if r.RouteCount() != 1 {
		t.Fatalf("RouteCount = %d after first DelRoute, want 1 (refs were 2)", r.RouteCount())
	}
	if err := r.DelRoute(remoteNetId); err != nil {
		t.Fatalf("second DelRoute: %v", err)
	}
}

// TestEnsureConnAfterRouteClose pins the closed-flag check: once a route is
// closed, ensureConn must report ErrMissingRoute instead of dialing. The
// gateway here is deliberately unreachable, so a missing check would surface
// a dial error rather than the route-gone error.
func TestEnsureConnAfterRouteClose(t *testing.T) {
	rt := &route{netId: remoteNetId, gateway: "127.0.0.1:1", owner: newTestRouter()}
	rt.close()
	if _, err := rt.ensureConn(); err != ads.ErrMissingRoute {
		t.Fatalf("ensureConn after close = %v, want ErrMissingRoute", err)
	}
}

// TestDelRouteDuringDialDropsOrphanConn is the conn-leak regression test:
// DelRoute racing an in-flight dial must not orphan the eventually-dialed
// conn. Whichever side wins the race, once AddRoute returns the route is
// gone from the table and the TCP connection that reached the listener is
// closed.
func TestDelRouteDuringDialDropsOrphanConn(t *testing.T) {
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

	r := newTestRouter()
	t.Cleanup(func() { r.Stop() })

	// AddRoute dials synchronously; run it in the background so DelRoute
	// can land while the dial is in flight.
	done := make(chan error, 1)
	go func() { done <- r.AddRoute(remoteNetId, ln.Addr().String()) }()

	var remote net.Conn
	select {
	case remote = <-accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("no connection reached the listener")
	}

	if err := r.DelRoute(remoteNetId); err != nil {
		t.Fatalf("DelRoute: %v", err)
	}

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("AddRoute did not return")
	}

	if r.RouteCount() != 0 {
		t.Fatal("route still registered after DelRoute")
	}

	// The accepted conn must be closed: a read on it hits EOF (the router
	// side is gone) instead of blocking.
	_ = remote.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := remote.Read(make([]byte, 1)); err == nil {
		t.Fatal("orphan route conn still open: read succeeded after DelRoute")
	}
}

// TestAddDelRouteConcurrent hammers the route table from many goroutines
// (run under -race): shared-NetId refcount churn — add phase, then del
// phase, so the table must drain each round — and independent add/del pairs
// on distinct NetIds. The listener closes every accepted conn immediately,
// which also exercises the conn-died-right-after-store path.
func TestAddDelRouteConcurrent(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	addr := ln.Addr().String()

	r := newTestRouter()
	t.Cleanup(func() { r.Stop() })

	shared := ads.NetId{192, 168, 1, 50, 1, 1}
	for round := 0; round < 10; round++ {
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = r.AddRoute(shared, addr)
			}()
		}
		wg.Wait()
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = r.DelRoute(shared)
			}()
		}
		wg.Wait()
		if n := r.RouteCount(); n != 0 {
			t.Fatalf("round %d: RouteCount = %d, want 0", round, n)
		}
	}

	// Independent add/del pairs on distinct NetIds: each goroutine's own
	// DelRoute always follows its AddRoute, so the table must drain.
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			netId := ads.NetId{10, 0, 0, byte(i), 1, 1}
			_ = r.AddRoute(netId, addr)
			_ = r.DelRoute(netId)
		}(i)
	}
	wg.Wait()
	if n := r.RouteCount(); n != 0 {
		t.Fatalf("RouteCount = %d after independent pairs, want 0", n)
	}
}
