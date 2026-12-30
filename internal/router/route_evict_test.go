package router

import (
	"io"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// holdRemote accepts every connection, forwards it to
// accepted, then discards incoming bytes without ever
// answering: a zombie peer holding the TCP session.
func holdRemote(t *testing.T, accepted chan net.Conn) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- c
			go func() { _, _ = io.Copy(io.Discard, c) }()
		}
	}()
	return ln
}

// newEvictRoute returns a router with a short pending
// timeout and a route dialed to a zombie peer, plus a
// func that forwards one request over that route and
// the channel carrying the peer-side conns.
func newEvictRoute(t *testing.T) (*Router, *route, func(uint32), chan net.Conn) {
	t.Helper()
	accepted := make(chan net.Conn, 8)
	ln := holdRemote(t, accepted)
	t.Cleanup(func() { ln.Close() })

	r := newTestRouter()
	r.requestTimeout = 20 * time.Millisecond
	if err := r.AddRoute(remoteNetId, ln.Addr().String()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	rt, err := r.routeFor(remoteNetId)
	if err != nil {
		t.Fatal(err)
	}
	cli, _ := newPipeConn()
	cli.port = 30000
	dial := func(invokeId uint32) {
		r.dispatch(cli, ads.Header{
			TargetNetId: remoteNetId, TargetPort: 851,
			SourcePort: cli.port, CmdId: ads.CmdRead, InvokeId: invokeId,
		}, []byte{0})
	}
	return r, rt, dial, accepted
}

// TestRouteConnEvictedAfterMisses: a peer that holds
// the conn open but never answers is evicted after
// maxConnMisses timeouts; the next request redials.
func TestRouteConnEvictedAfterMisses(t *testing.T) {
	r, rt, dial, _ := newEvictRoute(t)

	rt.mu.Lock()
	first := rt.conn
	rt.mu.Unlock()
	if first == nil {
		t.Fatal("route did not dial the fake remote")
	}

	// One expired pending per miss; the reaper (driven
	// manually here) must evict after maxConnMisses.
	for i := uint32(1); i <= maxConnMisses; i++ {
		dial(i)
	}
	time.Sleep(40 * time.Millisecond) // let all expire
	r.reapPending()

	rt.mu.Lock()
	if rt.conn != nil {
		rt.mu.Unlock()
		t.Fatal("zombie route conn was not evicted")
	}
	rt.mu.Unlock()

	// The next request must dial a fresh conn.
	dial(maxConnMisses + 1)
	rt.mu.Lock()
	second := rt.conn
	rt.mu.Unlock()
	if second == nil || second == first {
		t.Fatal("route did not redial after eviction")
	}
}

// TestRouteConnMissesResetByFrames: a frame received
// on the conn resets the miss counter, so a single
// expired pending cannot evict a live conn.
func TestRouteConnMissesResetByFrames(t *testing.T) {
	r, rt, _, accepted := newEvictRoute(t)

	rt.mu.Lock()
	c := rt.conn
	rt.mu.Unlock()
	if c == nil {
		t.Fatal("route did not dial the fake remote")
	}
	remote := <-accepted

	// One miss below the limit; a frame from the peer
	// must reset the counter.
	c.misses.Store(maxConnMisses - 1)
	resp := ads.Header{
		TargetNetId: testNetId, TargetPort: 30000,
		SourceNetId: remoteNetId, SourcePort: 851,
		CmdId: ads.CmdRead, StateFlags: ads.StateFlagResponse,
		InvokeId: 999,
	}
	if _, err := remote.Write(ads.EncodeFrame(resp, nil)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for c.misses.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if n := c.misses.Load(); n != 0 {
		t.Fatalf("miss counter = %d after received frame, want 0", n)
	}

	// One expired pending adds a single miss: below
	// the limit, so the conn must survive.
	r.mu.Lock()
	r.pending[pendingKey{port: 30000, invokeId: 7}] = &pendingReq{
		conn: &amsConn{}, route: rt, routeConn: c,
		clientPort: 30000, deadline: time.Now().Add(-time.Second),
	}
	r.mu.Unlock()
	r.reapPending()

	rt.mu.Lock()
	if rt.conn != c {
		rt.mu.Unlock()
		t.Fatal("live route conn was evicted")
	}
	rt.mu.Unlock()
	if n := c.misses.Load(); n != 1 {
		t.Fatalf("miss counter = %d after one expired pending, want 1", n)
	}
}
