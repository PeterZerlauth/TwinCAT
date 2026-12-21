package router

import (
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
)

// fakeHandler is an in-process FrameHandler for tests.
type fakeHandler struct {
	gotSrc    ads.Addr
	gotHdr    ads.Header
	gotPay    []byte
	respHdr   ads.Header
	respPay   []byte
	respErr   error
	callCount int
}

func (h *fakeHandler) HandleFrame(src ads.Addr, hdr ads.Header, payload []byte) (ads.Header, []byte, error) {
	h.gotSrc = src
	h.gotHdr = hdr
	h.gotPay = payload
	h.callCount++
	return h.respHdr, h.respPay, h.respErr
}

// pipePair returns a router-side amsConn and the test-side end of a pipe.
// Used where the router's writes are consumed concurrently by the test or
// by a goroutine (net.Pipe is synchronous).
func pipePair() (*amsConn, net.Conn) {
	a, b := net.Pipe()
	return &amsConn{Conn: a}, b
}

// TestDispatchLocalInProcess checks R5 case 1 with an in-process handler:
// the handler is called synchronously and the response goes back to the
// requesting conn with swapped addresses and the same invoke id.
func TestDispatchLocalInProcess(t *testing.T) {
	r := newTestRouter()
	h := &fakeHandler{respPay: []byte("pong")}
	ac, pc := newPipeConn()

	r.mu.Lock()
	err := r.bindPort(851, kindServer, ac, h)
	r.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	req := requestHeader(ads.CmdRead, 7, testNetId, 851, 30000, []byte("request-data"))
	r.handleFrame(ac, req, []byte("request-data"))

	hdr, payload := pc.nextFrame(t)
	if hdr.TargetPort != 30000 || hdr.SourcePort != 851 {
		t.Fatalf("response addrs = (%d→%d), want 30000→851", hdr.SourcePort, hdr.TargetPort)
	}
	if hdr.TargetNetId != testNetId || hdr.SourceNetId != testNetId {
		t.Fatalf("response net ids = %s→%s", hdr.SourceNetId, hdr.TargetNetId)
	}
	if hdr.StateFlags != ads.StateFlagResponse || hdr.InvokeId != 7 || hdr.ErrorCode != 0 {
		t.Fatalf("response header = %+v", hdr)
	}
	if string(payload) != "pong" {
		t.Fatalf("response payload = %q, want %q", payload, "pong")
	}
	if h.callCount != 1 {
		t.Fatalf("handler calls = %d, want 1", h.callCount)
	}
	if h.gotSrc.Port != 30000 || h.gotSrc.NetId != testNetId {
		t.Fatalf("handler src = %+v", h.gotSrc)
	}
	if string(h.gotPay) != "request-data" {
		t.Fatalf("handler payload = %q", h.gotPay)
	}
}

// TestDispatchLocalHandlerError checks that a handler error becomes the
// response's ErrorCode (header), with an empty payload when none given.
func TestDispatchLocalHandlerError(t *testing.T) {
	r := newTestRouter()
	h := &fakeHandler{respErr: &ads.Error{Code: ads.ErrSymbolNotFound.Code}}
	ac, pc := newPipeConn()

	r.mu.Lock()
	_ = r.bindPort(851, kindServer, ac, h)
	r.mu.Unlock()

	req := requestHeader(ads.CmdRead, 3, testNetId, 851, 30000, nil)
	r.handleFrame(ac, req, nil)

	hdr, payload := pc.nextFrame(t)
	if hdr.ErrorCode != ads.ErrSymbolNotFound.Code {
		t.Fatalf("error code = 0x%04X, want 0x%04X", hdr.ErrorCode, ads.ErrSymbolNotFound.Code)
	}
	if len(payload) != 0 {
		t.Fatalf("error payload = %q, want empty", payload)
	}
}

// TestDispatchUnknownPort checks R5 case 2: local NetId, unknown port →
// error response with the port-not-registered router code.
func TestDispatchUnknownPort(t *testing.T) {
	r := newTestRouter()
	ac, pc := newPipeConn()

	req := requestHeader(ads.CmdRead, 1, testNetId, 851, 30000, nil)
	r.handleFrame(ac, req, nil)

	hdr, _ := pc.nextFrame(t)
	if hdr.ErrorCode != ads.ErrPortNotRegistered.Code {
		t.Fatalf("error code = 0x%04X, want 0x%04X", hdr.ErrorCode, ads.ErrPortNotRegistered.Code)
	}
	if hdr.TargetPort != 30000 || hdr.InvokeId != 1 {
		t.Fatalf("error response addrs/invoke = %+v", hdr)
	}
}

// TestDispatchClientPortNotServed checks that a request addressed to a
// client port is never delivered to the client's conn; the requester gets
// the same port-not-registered error as for unknown ports (client ports
// never serve requests — DEVICENOTE pushes come in phase 2).
func TestDispatchClientPortNotServed(t *testing.T) {
	r := newTestRouter()

	// The client's conn owns port 30000; a separate conn sends the request.
	cliAc, cliPc := newPipeConn()
	reqAc, reqPc := newPipeConn()

	r.mu.Lock()
	_ = r.bindPort(30000, kindClient, cliAc, nil)
	r.mu.Unlock()

	req := requestHeader(ads.CmdRead, 1, testNetId, 30000, 30001, nil)
	r.handleFrame(reqAc, req, nil)

	// The client's conn must not receive the request frame.
	cliPc.mu.Lock()
	n := len(cliPc.writes)
	cliPc.mu.Unlock()
	if n != 0 {
		t.Fatalf("client port conn received %d writes, want 0", n)
	}

	// The requester gets a port-not-registered error response.
	hdr, _ := reqPc.nextFrame(t)
	if hdr.ErrorCode != ads.ErrPortNotRegistered.Code {
		t.Fatalf("error code = 0x%04X, want 0x%04X", hdr.ErrorCode, ads.ErrPortNotRegistered.Code)
	}
	if hdr.TargetPort != 30001 || hdr.InvokeId != 1 {
		t.Fatalf("error response addrs/invoke = %+v", hdr)
	}
}

// TestDispatchRemoteNoRoute checks that a request to an unregistered remote
// NetId gets the missing-route error.
func TestDispatchRemoteNoRoute(t *testing.T) {
	r := newTestRouter()
	ac, pc := newPipeConn()

	req := requestHeader(ads.CmdRead, 1, remoteNetId, 851, 30000, nil)
	r.handleFrame(ac, req, nil)

	hdr, _ := pc.nextFrame(t)
	if hdr.ErrorCode != ads.ErrMissingRoute.Code {
		t.Fatalf("error code = 0x%04X, want 0x%04X", hdr.ErrorCode, ads.ErrMissingRoute.Code)
	}
}

// TestDispatchRemoteForwarding checks R5 case 3 end to end over a pipe:
// the frame is stamped with the router-allocated internal port as source,
// written to the route conn, and the remote's response — addressed back to
// that internal port — is delivered to the client conn re-addressed to the
// port the client actually claimed.
func TestDispatchRemoteForwarding(t *testing.T) {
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
	t.Cleanup(func() { r.Close() })
	if err := r.AddRoute(remoteNetId, ln.Addr().String()); err != nil {
		t.Fatalf("AddRoute: %v", err)
	}

	cliAc, cliPeer := pipePair()
	cliAc.port = 30001 // internal port, as serveConn would allocate
	defer cliPeer.Close()

	// The client claims port 30000 on its request (every AdsLib client
	// process opens 30000 itself), while the router's internal port for
	// this conn is 30001.
	req := requestHeader(ads.CmdRead, 7, remoteNetId, 851, 30000, []byte("hello"))
	r.handleFrame(cliAc, req, []byte("hello"))

	// The fake remote router receives the forwarded frame.
	var remote net.Conn
	select {
	case remote = <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("remote router never accepted the route conn")
	}
	defer remote.Close()

	hdr, payload := readFrame(t, remote)
	if hdr.TargetNetId != remoteNetId || hdr.TargetPort != 851 {
		t.Fatalf("forwarded target = %s:%d", hdr.TargetNetId, hdr.TargetPort)
	}
	if hdr.SourceNetId != testNetId || hdr.SourcePort != 30001 {
		t.Fatalf("forwarded source = %s:%d, want stamped internal port", hdr.SourceNetId, hdr.SourcePort)
	}
	if string(payload) != "hello" {
		t.Fatalf("forwarded payload = %q", payload)
	}

	// The fake remote answers, addressed back to the internal port the
	// request was stamped with (as any responder echoing the source would).
	resp := ads.Header{
		TargetNetId: testNetId,
		TargetPort:  30001,
		SourceNetId: remoteNetId,
		SourcePort:  851,
		CmdId:       ads.CmdRead,
		StateFlags:  ads.StateFlagResponse,
		InvokeId:    7,
		Length:      4,
	}
	if _, err := remote.Write(ads.EncodeFrame(resp, []byte("pong"))); err != nil {
		t.Fatal(err)
	}

	// The client must receive the response re-addressed to its claimed
	// port 30000: AdsLib matches responses by the local port it opened,
	// so a reply left addressed to the internal port is dropped.
	gotHdr, gotPay := readFrame(t, cliPeer)
	if gotHdr.TargetPort != 30000 || gotHdr.InvokeId != 7 || gotHdr.ErrorCode != 0 {
		t.Fatalf("delivered response = %+v, want TargetPort 30000", gotHdr)
	}
	if string(gotPay) != "pong" {
		t.Fatalf("delivered payload = %q, want %q", gotPay, "pong")
	}
}

// TestDeliverResponseRestoresClientPort is the regression test for the
// internal-port rewrite on the out-of-process server path: a reply that
// comes back addressed to the router's internal port must be re-addressed
// to the port the client claimed on its request before being delivered.
func TestDeliverResponseRestoresClientPort(t *testing.T) {
	r := newTestRouter()

	cliAc, cliPc := newPipeConn()
	cliAc.port = 30001 // internal port, as serveConn would allocate

	srvAc, srvPc := newPipeConn()
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	// A client claiming port 30000 reads server port 851.
	req := requestHeader(ads.CmdRead, 5, testNetId, 851, 30000, []byte("q"))
	r.handleFrame(cliAc, req, []byte("q"))

	// The server conn sees the request stamped with the internal port.
	fhdr, _ := srvPc.nextFrame(t)
	if fhdr.SourcePort != 30001 {
		t.Fatalf("forwarded source port = %d, want internal 30001", fhdr.SourcePort)
	}

	// The server replies, addressed back to the internal port.
	resp := ads.Header{
		TargetNetId: testNetId,
		TargetPort:  30001,
		SourceNetId: testNetId,
		SourcePort:  851,
		CmdId:       ads.CmdRead,
		StateFlags:  ads.StateFlagResponse,
		InvokeId:    5,
		Length:      2,
	}
	r.handleFrame(srvAc, resp, []byte("ok"))

	// The client receives the reply re-addressed to its claimed port.
	hdr, payload := cliPc.nextFrame(t)
	if hdr.TargetPort != 30000 {
		t.Fatalf("delivered TargetPort = %d, want client-claimed 30000", hdr.TargetPort)
	}
	if hdr.SourcePort != 851 || hdr.InvokeId != 5 {
		t.Fatalf("delivered response = %+v", hdr)
	}
	if string(payload) != "ok" {
		t.Fatalf("delivered payload = %q, want %q", payload, "ok")
	}
}

// TestDelRouteRefcount checks the C++ mapping refcount semantics: routes
// are reused, and only the last DelRoute closes the connection.
func TestDelRouteRefcount(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 1)
	remoteClosed := make(chan struct{})
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		accepted <- c
		// Reading until the router closes its side.
		buf := make([]byte, 6)
		_, _ = c.Read(buf)
		close(remoteClosed)
	}()

	r := newTestRouter()
	if err := r.AddRoute(remoteNetId, ln.Addr().String()); err != nil {
		t.Fatal(err)
	}
	if err := r.AddRoute(remoteNetId, ln.Addr().String()); err != nil {
		t.Fatal(err)
	}

	r.mu.Lock()
	rt := r.routes[remoteNetId]
	r.mu.Unlock()
	if rt == nil || rt.refs != 2 {
		t.Fatalf("refs after two AddRoutes = %+v, want 2", rt)
	}

	if err := r.DelRoute(remoteNetId); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	rt = r.routes[remoteNetId]
	r.mu.Unlock()
	if rt == nil || rt.refs != 1 {
		t.Fatal("route removed after first DelRoute, want refs 1")
	}

	if err := r.DelRoute(remoteNetId); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	_, still := r.routes[remoteNetId]
	r.mu.Unlock()
	if still {
		t.Fatal("route still present after last DelRoute")
	}

	select {
	case <-remoteClosed:
	case <-time.After(2 * time.Second):
		t.Fatal("remote conn not closed by last DelRoute")
	}
}

// TestConnCloseReleasesPort checks that a closed inbound conn releases the
// ports bound to it (serveConn cleanup path).
func TestConnCloseReleasesPort(t *testing.T) {
	r := newTestRouter()
	a, b := net.Pipe()
	go r.serveConn(a)

	// Open a port over the live conn.
	payload := ads.OpenPortRequest{NetId: testNetId}.Encode()
	if _, err := b.Write(ads.EncodeFrame(requestHeader(ads.CmdOpenPort, 1, testNetId, 0, 0, payload), payload)); err != nil {
		t.Fatal(err)
	}
	readFrame(t, b) // response

	r.mu.Lock()
	p := r.portOf(30000)
	r.mu.Unlock()
	if p == nil {
		t.Fatal("port 30000 not bound after open")
	}

	// Closing the peer ends serveConn, which must release the port.
	b.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		p = r.portOf(30000)
		r.mu.Unlock()
		if p == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("port 30000 not released after conn close")
}

// TestReapPending verifies that the background reaper removes stale entries
// from the pending table but leaves fresh ones alone.
func TestReapPending(t *testing.T) {
	r := newTestRouter()
	keyStale := pendingKey{port: 1, invokeId: 1}
	keyFresh := pendingKey{port: 2, invokeId: 2}

	r.mu.Lock()
	r.pending[keyStale] = &pendingReq{
		conn:     &amsConn{},
		deadline: time.Now().Add(-1 * time.Second),
	}
	r.pending[keyFresh] = &pendingReq{
		conn:     &amsConn{},
		deadline: time.Now().Add(10 * time.Second),
	}
	r.mu.Unlock()

	r.reapPending()

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.pending[keyStale]; ok {
		t.Error("stale pending entry was not reaped")
	}
	if _, ok := r.pending[keyFresh]; !ok {
		t.Error("fresh pending entry was incorrectly reaped")
	}
}
