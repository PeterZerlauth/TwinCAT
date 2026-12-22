package router

import (
	"bytes"
	"errors"
	"io"
	"net"
	"sync"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Test netIds used across the router tests.
var (
	testNetId   = ads.NetId{192, 168, 1, 20, 1, 1}
	remoteNetId = ads.NetId{192, 168, 1, 21, 1, 1}
)

// newTestRouter returns a router that is not listening (for unit tests).
func newTestRouter() *Router {
	return NewRouterWithNetId(testNetId, "")
}

// pipeConn is a net.Conn double that buffers everything the router writes
// to it. net.Pipe is synchronous (writes block until read), which would
// deadlock unit tests that call the router's frame handlers synchronously;
// this double records frames for later inspection instead. Only Write is
// ever called on it by the router in these tests.
type pipeConn struct {
	net.Conn // embedded nil interface; only Write is used
	mu       sync.Mutex
	writes   [][]byte
}

// newPipeConn returns a router-side amsConn and the recording double.
func newPipeConn() (*amsConn, *pipeConn) {
	pc := &pipeConn{}
	return &amsConn{Conn: pc}, pc
}

func (c *pipeConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = append(c.writes, append([]byte(nil), b...))
	return len(b), nil
}

// nextFrame decodes and removes the next frame the router wrote.
func (c *pipeConn) nextFrame(t *testing.T) (ads.Header, []byte) {
	t.Helper()
	c.mu.Lock()
	var frame []byte
	if len(c.writes) == 0 {
		c.mu.Unlock()
		t.Fatal("router wrote no frame")
	}
	frame = c.writes[0]
	c.writes = c.writes[1:]
	c.mu.Unlock()
	hdr, payload, err := ads.DecodeFrame(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("decoding written frame: %v", err)
	}
	return hdr, payload
}

// readFrame decodes one frame from r, failing the test on error.
func readFrame(t *testing.T, r io.Reader) (ads.Header, []byte) {
	t.Helper()
	hdr, payload, err := ads.DecodeFrame(r)
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	return hdr, payload
}

// requestHeader builds a request header for tests. The AoE Length field is
// synced to the payload length as the wire format requires: DecodeFrame
// rejects (and resyncs past) frames whose declared length disagrees.
func requestHeader(cmd uint16, invokeId uint32, targetNetId ads.NetId, targetPort, srcPort uint16, payload []byte) ads.Header {
	return ads.Header{
		TargetNetId: targetNetId,
		TargetPort:  targetPort,
		SourceNetId: testNetId,
		SourcePort:  srcPort,
		CmdId:       cmd,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    invokeId,
		Length:      uint32(len(payload)),
	}
}

// TestAllocatePortFirstFree checks the C++ OpenPort scan semantics: first
// free slot in 30000..30127, reuse after release.
func TestAllocatePortFirstFree(t *testing.T) {
	r := newTestRouter()
	r.mu.Lock()
	defer r.mu.Unlock()

	port, err := r.allocatePort()
	if err != nil || port != 30000 {
		t.Fatalf("first allocatePort = (%d, %v), want (30000, nil)", port, err)
	}
	if err := r.bindPort(port, kindClient, nil, nil); err != nil {
		t.Fatal(err)
	}
	port, err = r.allocatePort()
	if err != nil || port != 30001 {
		t.Fatalf("second allocatePort = (%d, %v), want (30001, nil)", port, err)
	}
	r.releasePort(30000)
	port, err = r.allocatePort()
	if err != nil || port != 30000 {
		t.Fatalf("allocatePort after release = (%d, %v), want (30000, nil)", port, err)
	}
}

// TestAllocatePortExhausted checks that a full pool returns the
// no-more-queues router error.
func TestAllocatePortExhausted(t *testing.T) {
	r := newTestRouter()
	r.mu.Lock()
	defer r.mu.Unlock()

	for i := 0; i < ads.NumPortsMax; i++ {
		port, err := r.allocatePort()
		if err != nil {
			t.Fatalf("allocatePort %d: %v", i, err)
		}
		if err := r.bindPort(port, kindClient, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	_, err := r.allocatePort()
	if err == nil {
		t.Fatal("allocatePort on full pool: want error, got nil")
	}
	var ae *ads.Error
	if !errors.As(err, &ae) || ae.Code != ads.ErrNoMoreQueues.Code {
		t.Fatalf("allocatePort on full pool = %v, want no-more-queues (0x0508)", err)
	}
}

// TestOpenPortControl exercises the CmdOpenPort/CmdClosePort control plane
// under the per-conn port model: an open reports the conn's own port
// (idempotent — one client port per conn), a second conn gets the next free
// port, and closing releases the port for reuse.
func TestOpenPortControl(t *testing.T) {
	r := newTestRouter()
	ac, pc := newPipeConn()

	// First open → port 30000, bound to this conn as a client port.
	payload := ads.OpenPortRequest{NetId: testNetId}.Encode()
	req := requestHeader(ads.CmdOpenPort, 1, testNetId, 0, 0, payload)
	r.handleControlFrame(ac, req, payload)
	hdr, resp := pc.nextFrame(t)
	if hdr.StateFlags != ads.StateFlagResponse || hdr.InvokeId != 1 || hdr.ErrorCode != 0 {
		t.Fatalf("open response header = %+v", hdr)
	}
	or, err := ads.ParseOpenPortResponse(resp)
	if err != nil || or.Result != 0 || or.Port != 30000 {
		t.Fatalf("open response = %+v, %v; want {0 30000}", or, err)
	}

	r.mu.Lock()
	p := r.portOf(30000)
	r.mu.Unlock()
	if p == nil || p.kind != kindClient || p.conn != ac {
		t.Fatalf("port 30000 not bound to conn as client port: %+v", p)
	}

	// Opening again on the same conn returns the same port: the conn's
	// internal port is its wire identity, not a fresh allocation.
	r.handleControlFrame(ac, requestHeader(ads.CmdOpenPort, 2, testNetId, 0, 0, payload), payload)
	_, resp = pc.nextFrame(t)
	or, _ = ads.ParseOpenPortResponse(resp)
	if or.Port != 30000 {
		t.Fatalf("second open on same conn = %d, want 30000 (idempotent)", or.Port)
	}

	// A second conn gets the next free port while the first is held.
	ac2, pc2 := newPipeConn()
	r.handleControlFrame(ac2, requestHeader(ads.CmdOpenPort, 1, testNetId, 0, 0, payload), payload)
	_, resp = pc2.nextFrame(t)
	or, _ = ads.ParseOpenPortResponse(resp)
	if or.Port != 30001 {
		t.Fatalf("second conn open port = %d, want 30001", or.Port)
	}

	// Close 30000 → released; reopening yields 30000 again.
	closePay := ads.ClosePortRequest{Port: 30000}.Encode()
	r.handleControlFrame(ac, requestHeader(ads.CmdClosePort, 3, testNetId, 0, 0, closePay),
		closePay)
	_, resp = pc.nextFrame(t)
	rr, _ := ads.ParseResultResponse(resp)
	if rr.Result != 0 {
		t.Fatalf("close result = %d, want 0", rr.Result)
	}
	r.mu.Lock()
	p = r.portOf(30000)
	r.mu.Unlock()
	if p != nil {
		t.Fatal("port 30000 still bound after close")
	}

	r.handleControlFrame(ac, requestHeader(ads.CmdOpenPort, 4, testNetId, 0, 0, payload), payload)
	_, resp = pc.nextFrame(t)
	or, _ = ads.ParseOpenPortResponse(resp)
	if or.Port != 30000 {
		t.Fatalf("reopened port = %d, want 30000 (reuse)", or.Port)
	}
}

// TestOpenPortExhaustion checks the client port pool exhaustion error.
func TestOpenPortExhaustion(t *testing.T) {
	r := newTestRouter()
	ac, pc := newPipeConn()

	r.mu.Lock()
	for i := 0; i < ads.NumPortsMax; i++ {
		port, _ := r.allocatePort()
		_ = r.bindPort(port, kindClient, ac, nil)
	}
	r.mu.Unlock()

	openPay := ads.OpenPortRequest{NetId: testNetId}.Encode()
	r.handleControlFrame(ac, requestHeader(ads.CmdOpenPort, 1, testNetId, 0, 0, openPay),
		openPay)
	_, resp := pc.nextFrame(t)
	or, _ := ads.ParseOpenPortResponse(resp)
	if or.Result != ads.ErrNoMoreQueues.Code {
		t.Fatalf("exhausted open result = 0x%04X, want 0x%04X", or.Result, ads.ErrNoMoreQueues.Code)
	}
}

// TestRegisterPortControl exercises CmdRegisterPort: config ports bind,
// duplicates and client-pool ports are rejected, port 0 is invalid.
func TestRegisterPortControl(t *testing.T) {
	r := newTestRouter()
	ac, pc := newPipeConn()

	// Port 851 (PLC-style) registers fine.
	regPay := ads.RegisterPortRequest{NetId: testNetId, Port: 851}.Encode()
	r.handleControlFrame(ac, requestHeader(ads.CmdRegisterPort, 1, testNetId, 0, 0, regPay),
		regPay)
	_, resp := pc.nextFrame(t)
	rr, _ := ads.ParseResultResponse(resp)
	if rr.Result != 0 {
		t.Fatalf("register 851 result = 0x%04X, want 0", rr.Result)
	}
	r.mu.Lock()
	p := r.portOf(851)
	r.mu.Unlock()
	if p == nil || p.kind != kindServer || p.conn != ac {
		t.Fatalf("port 851 not bound as server port: %+v", p)
	}

	// Duplicate registration → port already in use.
	r.handleControlFrame(ac, requestHeader(ads.CmdRegisterPort, 2, testNetId, 0, 0, regPay),
		regPay)
	_, resp = pc.nextFrame(t)
	rr, _ = ads.ParseResultResponse(resp)
	if rr.Result != ads.ErrPortAlreadyInUse.Code {
		t.Fatalf("duplicate register result = 0x%04X, want 0x%04X", rr.Result, ads.ErrPortAlreadyInUse.Code)
	}

	// Client-pool port → rejected.
	poolPay := ads.RegisterPortRequest{NetId: testNetId, Port: 30050}.Encode()
	r.handleControlFrame(ac, requestHeader(ads.CmdRegisterPort, 3, testNetId, 0, 0, poolPay),
		poolPay)
	_, resp = pc.nextFrame(t)
	rr, _ = ads.ParseResultResponse(resp)
	if rr.Result != ads.ErrPortAlreadyInUse.Code {
		t.Fatalf("client-pool register result = 0x%04X, want 0x%04X", rr.Result, ads.ErrPortAlreadyInUse.Code)
	}

	// Port 0 registers the conn as a client (decision 2026-12-22), not a
	// server: success, and the conn gets its router-allocated pool port —
	// this fresh conn owns none yet, so 30000 is bound as kindClient.
	zeroPay := ads.RegisterPortRequest{NetId: testNetId, Port: 0}.Encode()
	r.handleControlFrame(ac, requestHeader(ads.CmdRegisterPort, 4, testNetId, 0, 0, zeroPay),
		zeroPay)
	_, resp = pc.nextFrame(t)
	rr, _ = ads.ParseResultResponse(resp)
	if rr.Result != 0 {
		t.Fatalf("port-0 register result = 0x%04X, want 0", rr.Result)
	}
	r.mu.Lock()
	p = r.portOf(30000)
	r.mu.Unlock()
	if p == nil || p.kind != kindClient || p.conn != ac {
		t.Fatalf("port-0 register did not bind a client port: %+v", p)
	}

	// Registering again with Port 0 is idempotent: the conn keeps its port.
	r.handleControlFrame(ac, requestHeader(ads.CmdRegisterPort, 5, testNetId, 0, 0, zeroPay),
		zeroPay)
	_, resp = pc.nextFrame(t)
	rr, _ = ads.ParseResultResponse(resp)
	if rr.Result != 0 {
		t.Fatalf("second port-0 register result = 0x%04X, want 0", rr.Result)
	}
	r.mu.Lock()
	p = r.portOf(30000)
	r.mu.Unlock()
	if p == nil || p.kind != kindClient || p.conn != ac {
		t.Fatalf("second port-0 register lost the client port: %+v", p)
	}
}

// TestClosePortForeign checks that a conn cannot close a port owned by
// another conn.
func TestClosePortForeign(t *testing.T) {
	r := newTestRouter()
	acA, pcA := newPipeConn()
	acB, pcB := newPipeConn()

	openPay := ads.OpenPortRequest{NetId: testNetId}.Encode()
	r.handleControlFrame(acA, requestHeader(ads.CmdOpenPort, 1, testNetId, 0, 0, openPay),
		openPay)
	pcA.nextFrame(t) // port 30000 owned by acA

	closePay := ads.ClosePortRequest{Port: 30000}.Encode()
	r.handleControlFrame(acB, requestHeader(ads.CmdClosePort, 2, testNetId, 0, 0, closePay),
		closePay)
	_, resp := pcB.nextFrame(t)
	rr, _ := ads.ParseResultResponse(resp)
	if rr.Result != ads.ErrPortNotRegistered.Code {
		t.Fatalf("foreign close result = 0x%04X, want 0x%04X", rr.Result, ads.ErrPortNotRegistered.Code)
	}

	r.mu.Lock()
	p := r.portOf(30000)
	r.mu.Unlock()
	if p == nil {
		t.Fatal("port 30000 released by foreign close")
	}
}

// TestServeConnPoolExhaustion checks the known-limitation path in
// serveConn: with the client pool full, an inbound conn gets a bare TCP
// close instead of the 0x0508 error openPort would return lazily (the
// rejection is logged; see serveConn's doc comment). The exhausted path
// never reads from the conn, so calling serveConn synchronously is safe.
func TestServeConnPoolExhaustion(t *testing.T) {
	r := newTestRouter()

	// Fill the whole client pool.
	r.mu.Lock()
	for i := 0; i < ads.NumPortsMax; i++ {
		port, err := r.allocatePort()
		if err != nil {
			r.mu.Unlock()
			t.Fatalf("allocatePort %d: %v", i, err)
		}
		if err := r.bindPort(port, kindClient, nil, nil); err != nil {
			r.mu.Unlock()
			t.Fatal(err)
		}
	}
	r.mu.Unlock()

	a, b := net.Pipe()
	r.serveConn(a) // must return immediately, closing a

	// The conn was closed: reads on the other end of the pipe fail
	// immediately instead of blocking.
	if _, err := b.Read(make([]byte, 1)); err == nil {
		t.Fatal("inbound conn still open after pool exhaustion")
	}
}
