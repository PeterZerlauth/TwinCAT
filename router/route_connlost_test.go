package router

import (
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// vanishRemote accepts one conn, reads the first
// bytes, then closes: the peer disappears mid-request.
func vanishRemote(t *testing.T, accepted chan net.Conn) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		accepted <- c
		buf := make([]byte, 4096)
		_, _ = c.Read(buf) // wait for the request, then vanish
		_ = c.Close()
	}()
	return ln
}

// waitPipeFrame polls a pipe double until the router
// wrote a frame, then decodes and removes it.
func waitPipeFrame(t *testing.T, pc *pipeConn, timeout time.Duration) (ads.Header, []byte) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		pc.mu.Lock()
		n := len(pc.writes)
		pc.mu.Unlock()
		if n > 0 {
			return pc.nextFrame(t)
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no frame arrived from the router in time")
	return ads.Header{}, nil
}

// TestRouteConnLostFailsPending: when the remote peer
// closes the route conn mid-request, the client gets an
// error response right away — no 30s pend timeout.
func TestRouteConnLostFailsPending(t *testing.T) {
	accepted := make(chan net.Conn, 1)
	ln := vanishRemote(t, accepted)
	t.Cleanup(func() { ln.Close() })

	r := newTestRouter() // default 30s pending timeout
	if err := r.AddRoute(remoteNetId, ln.Addr().String()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Stop() })

	cli, pc := newPipeConn()
	cli.port = 30000
	r.dispatch(cli, ads.Header{
		TargetNetId: remoteNetId, TargetPort: 851,
		SourcePort: cli.port, CmdId: ads.CmdRead, InvokeId: 42,
	}, []byte{0})

	hdr, _ := waitPipeFrame(t, pc, 2*time.Second)
	if hdr.ErrorCode != ads.ErrHostUnreachable.Code {
		t.Errorf("error code = 0x%04X, want 0x%04X",
			hdr.ErrorCode, ads.ErrHostUnreachable.Code)
	}
	if hdr.InvokeId != 42 || hdr.CmdId != ads.CmdRead {
		t.Errorf("response not matched to request: invokeId=%d cmd=0x%04X",
			hdr.InvokeId, hdr.CmdId)
	}
	if hdr.TargetPort != cli.port {
		t.Errorf("target port = %d, want client port %d", hdr.TargetPort, cli.port)
	}

	r.mu.Lock()
	n := len(r.pending)
	r.mu.Unlock()
	if n != 0 {
		t.Errorf("pending table still holds %d entries", n)
	}
}

// TestFailPendingOnConnSelective: only pendings on
// the dead conn are answered; others stay pending.
func TestFailPendingOnConnSelective(t *testing.T) {
	r := newTestRouter()
	t.Cleanup(func() { _ = r.Stop() })

	dead := &amsConn{isRoute: true}
	other := &amsConn{isRoute: true}
	cliA, pcA := newPipeConn()
	cliB, _ := newPipeConn()
	r.mu.Lock()
	r.pending[pendingKey{port: 1, invokeId: 1}] = &pendingReq{
		conn: cliA, routeConn: dead, clientPort: 1,
		req:      ads.Header{CmdId: ads.CmdRead, TargetPort: 851, InvokeId: 1},
		deadline: time.Now().Add(time.Minute),
	}
	r.pending[pendingKey{port: 2, invokeId: 2}] = &pendingReq{
		conn: cliB, routeConn: other, clientPort: 2,
		req:      ads.Header{CmdId: ads.CmdRead, TargetPort: 851, InvokeId: 2},
		deadline: time.Now().Add(time.Minute),
	}
	r.mu.Unlock()

	if n := r.failPendingOnConn(dead, ads.ErrHostUnreachable); n != 1 {
		t.Fatalf("failed count = %d, want 1", n)
	}
	hdr, _ := pcA.nextFrame(t)
	if hdr.ErrorCode != ads.ErrHostUnreachable.Code {
		t.Errorf("error code = 0x%04X, want 0x%04X",
			hdr.ErrorCode, ads.ErrHostUnreachable.Code)
	}
	if hdr.InvokeId != 1 {
		t.Errorf("invokeId = %d, want 1", hdr.InvokeId)
	}

	r.mu.Lock()
	_, alive := r.pending[pendingKey{port: 2, invokeId: 2}]
	r.mu.Unlock()
	if !alive {
		t.Fatal("pending on the live conn was dropped")
	}
}
