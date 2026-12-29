package router

import (
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestAddRouteGatewayMismatch: re-add must fail.
// Gateway mismatch errors; refcount stays untouched.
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

	// Rejected add did not bump the refcount.
	if err := r.DelRoute(remoteNetId); err != nil {
		t.Fatalf("DelRoute: %v", err)
	}
	if r.RouteCount() != 0 {
		t.Fatalf("RouteCount = %d after DelRoute, want 0", r.RouteCount())
	}

	// Same gateway can be re-added (refs++ path).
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

// TestEnsureConnAfterRouteClose: no dial after close.
// Closed route → ErrMissingRoute, not a dial error.
func TestEnsureConnAfterRouteClose(t *testing.T) {
	rt := &route{netId: remoteNetId, gateway: "127.0.0.1:1", owner: newTestRouter()}
	rt.close()
	if _, err := rt.ensureConn(); !errors.Is(err, ads.ErrMissingRoute) {
		t.Fatalf("ensureConn after close = %v, want ErrMissingRoute", err)
	}
}

// TestDelRouteDuringDialDropsOrphanConn: no orphans.
// Whichever side wins, the dialed conn is closed.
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

	// AddRoute dials synchronously: run it in background.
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

	// The accepted conn must be closed: reads hit EOF.
	_ = remote.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := remote.Read(make([]byte, 1)); err == nil {
		t.Fatal("orphan route conn still open: read succeeded after DelRoute")
	}
}

// TestAddDelRouteConcurrent: concurrent churn.
// Add/del phases drain the table each round.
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

	// Independent add/del pairs on distinct NetIds.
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

// TestRouteDialTimeoutFastFail: a short per-route bound
// caps a hung TLS handshake at the bound.
func TestRouteDialTimeoutFastFail(t *testing.T) {
	// Accept-and-hold listener: TCP connects, then silence.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var mu sync.Mutex
	var held []net.Conn
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			c.Close()
		}
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()

	certFile, keyFile := writeSelfSignedCert(t)
	tlsCfg := &TlsConfig{Mode: "SelfSigned", Fingerprint: certFingerprint(t, certFile, keyFile)}

	r := newTestRouter()
	start := time.Now()
	err = r.addRoute(remoteNetId, ln.Addr().String(), tlsCfg, 300*time.Millisecond)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("addRoute to a silent peer: want error, got nil")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("dial took %v, want it capped near 300ms", elapsed)
	}
	var de *dialError
	if !errors.As(err, &de) || !de.tls {
		t.Fatalf("err = %v, want a TLS dialError", err)
	}
}

// TestRouteTLSDialBoundsExchange: a peer that handshakes
// but stalls connect-info must not wedge the route.
func TestRouteTLSDialBoundsExchange(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var mu sync.Mutex
	var held []net.Conn
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			c.Close()
		}
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				// Handshake, then stall: never answer the
				// client's TlsConnectInfo request.
				if tc, ok := c.(*tls.Conn); ok {
					_ = tc.Handshake()
				}
				mu.Lock()
				held = append(held, c)
				mu.Unlock()
			}(c)
		}
	}()

	r := newTestRouter()
	tlsCfg := &TlsConfig{Mode: "SelfSigned", Fingerprint: certFingerprint(t, certFile, keyFile)}
	start := time.Now()
	err = r.addRoute(remoteNetId, ln.Addr().String(), tlsCfg, 300*time.Millisecond)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("addRoute to a stalling peer: want error, got nil")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("dial took %v, want the exchange capped near 300ms", elapsed)
	}
	if !strings.Contains(err.Error(), "tls connect info") {
		t.Fatalf("err = %v, want a connect-info exchange failure", err)
	}
}
