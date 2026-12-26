package router

import (
	"bytes"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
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

// pipePair returns a router amsConn and a pipe end.
// Use where the test reads concurrently with writes.
func pipePair() (*amsConn, net.Conn) {
	a, b := net.Pipe()
	return &amsConn{Conn: a}, b
}

// TestDispatchLocalInProcess: in-process dispatch.
// Response returns with swapped addresses.
func TestDispatchLocalInProcess(t *testing.T) {
	r := newTestRouter()
	h := &fakeHandler{respPay: []byte("pong")}
	ac, pc := newPipeConn()
	ac.port = 30000 // inbound conns always carry a pool port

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

// TestDispatchLocalHandlerError: error → ErrorCode.
func TestDispatchLocalHandlerError(t *testing.T) {
	r := newTestRouter()
	h := &fakeHandler{respErr: &ads.Error{Code: ads.ErrSymbolNotFound.Code}}
	ac, pc := newPipeConn()
	ac.port = 30000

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

// TestDispatchUnknownPort: unknown port → error.
func TestDispatchUnknownPort(t *testing.T) {
	r := newTestRouter()
	ac, pc := newPipeConn()
	ac.port = 30000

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

// TestDispatchClientPortNotServed: never served.
// Requester gets the port-not-registered error.
func TestDispatchClientPortNotServed(t *testing.T) {
	r := newTestRouter()

	// Client conn owns port 30000; another conn sends.
	cliAc, cliPc := newPipeConn()
	cliAc.port = 30000
	reqAc, reqPc := newPipeConn()
	reqAc.port = 30001

	r.mu.Lock()
	_ = r.bindPort(30000, kindClient, cliAc, nil)
	r.mu.Unlock()

	req := requestHeader(ads.CmdRead, 1, testNetId, 30000, 30001, nil)
	r.handleFrame(reqAc, req, nil)

	// Client conn must not receive the request frame.
	cliPc.mu.Lock()
	n := len(cliPc.writes)
	cliPc.mu.Unlock()
	if n != 0 {
		t.Fatalf("client port conn received %d writes, want 0", n)
	}

	// Requester gets a port-not-registered error.
	hdr, _ := reqPc.nextFrame(t)
	if hdr.ErrorCode != ads.ErrPortNotRegistered.Code {
		t.Fatalf("error code = 0x%04X, want 0x%04X", hdr.ErrorCode, ads.ErrPortNotRegistered.Code)
	}
	if hdr.TargetPort != 30001 || hdr.InvokeId != 1 {
		t.Fatalf("error response addrs/invoke = %+v", hdr)
	}
}

// TestDispatchRemoteNoRoute: missing-route error.
func TestDispatchRemoteNoRoute(t *testing.T) {
	r := newTestRouter()
	ac, pc := newPipeConn()
	ac.port = 30000

	req := requestHeader(ads.CmdRead, 1, remoteNetId, 851, 30000, nil)
	r.handleFrame(ac, req, nil)

	hdr, _ := pc.nextFrame(t)
	if hdr.ErrorCode != ads.ErrMissingRoute.Code {
		t.Fatalf("error code = 0x%04X, want 0x%04X", hdr.ErrorCode, ads.ErrMissingRoute.Code)
	}
}

// TestDispatchRemoteForwarding: full remote path.
// Replies to the internal port reach the claimed port.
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
	t.Cleanup(func() { r.Stop() })
	if err := r.AddRoute(remoteNetId, ln.Addr().String()); err != nil {
		t.Fatalf("AddRoute: %v", err)
	}

	cliAc, cliPeer := pipePair()
	cliAc.port = 30001 // internal port, as serveConn would allocate
	defer cliPeer.Close()

	// Client claims 30000; internal port is 30001.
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

	// Remote answers to the stamped internal port.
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

	// Client must get the reply re-addressed to 30000.
	// AdsLib matches replies by the port it opened.
	gotHdr, gotPay := readFrame(t, cliPeer)
	if gotHdr.TargetPort != 30000 || gotHdr.InvokeId != 7 || gotHdr.ErrorCode != 0 {
		t.Fatalf("delivered response = %+v, want TargetPort 30000", gotHdr)
	}
	if string(gotPay) != "pong" {
		t.Fatalf("delivered payload = %q, want %q", gotPay, "pong")
	}
}

// TestDeliverResponseRestoresClientPort: rewrites.
// Internal-port replies are re-addressed to claims.
func TestDeliverResponseRestoresClientPort(t *testing.T) {
	r := newTestRouter()

	cliAc, cliPc := newPipeConn()
	cliAc.port = 30001 // internal port, as serveConn would allocate

	srvAc, srvPc := newPipeConn()
	srvAc.port = 30000
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	// A client claiming port 30000 reads server port 851.
	req := requestHeader(ads.CmdRead, 5, testNetId, 851, 30000, []byte("q"))
	r.handleFrame(cliAc, req, []byte("q"))

	// Server conn sees the request stamped internally.
	fhdr, _ := srvPc.nextFrame(t)
	if fhdr.SourcePort != 30001 {
		t.Fatalf("forwarded source port = %d, want internal 30001", fhdr.SourcePort)
	}

	// Server replies to the internal port.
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

	// Client receives the reply re-addressed to 30000.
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

// TestDeliverPushRestoresClientPort: push forwarding.
// cmdId decides push vs response; pending intact.
func TestDeliverPushRestoresClientPort(t *testing.T) {
	r := newTestRouter()

	cliAc, cliPc := newPipeConn()
	cliAc.port = 30001 // internal port, as serveConn would allocate
	r.mu.Lock()
	_ = r.bindPort(30001, kindClient, cliAc, nil)
	r.mu.Unlock()

	srvAc, srvPc := newPipeConn()
	srvAc.port = 30000
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	// Client claims 30000, sends ADD (0x06) to port 851.
	addPay := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   1,
		CbSample:  4,
		TransMode: ads.TransServerOnCha,
	}.Encode()
	r.handleFrame(cliAc, requestHeader(ads.CmdAddDevNote, 5, testNetId, 851, 30000, addPay), addPay)

	// Server conn sees the ADD stamped internally.
	fhdr, fpay := srvPc.nextFrame(t)
	if fhdr.CmdId != ads.CmdAddDevNote || fhdr.SourcePort != 30001 {
		t.Fatalf("forwarded ADD = %+v, want cmdId 0x06 from internal port 30001", fhdr)
	}
	if !bytes.Equal(fpay, addPay) {
		t.Fatalf("forwarded ADD payload = %x, want %x", fpay, addPay)
	}

	// Server pushes to the internal port with router NetId.
	pushPay := ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: 116444736000000000 + 1,
		Samples:   []ads.DevNoteSample{{Handle: 42, Data: []byte{1, 2, 3, 4}}},
	}})
	push := ads.Header{
		TargetNetId: testNetId,
		TargetPort:  30001,
		SourceNetId: testNetId,
		SourcePort:  851,
		CmdId:       ads.CmdDevNote,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    9,
		Length:      uint32(len(pushPay)),
	}
	r.handleFrame(srvAc, push, pushPay)

	// Client receives the push re-addressed to 30000.
	hdr, payload := cliPc.nextFrame(t)
	if hdr.TargetPort != 30000 {
		t.Fatalf("delivered TargetPort = %d, want client-claimed 30000", hdr.TargetPort)
	}
	if hdr.CmdId != ads.CmdDevNote || hdr.SourcePort != 851 || hdr.InvokeId != 9 {
		t.Fatalf("delivered push header = %+v", hdr)
	}
	if !bytes.Equal(payload, pushPay) {
		t.Fatalf("delivered payload = %x, want %x", payload, pushPay)
	}

	// Response-flagged push is still delivered as push.
	respFlagged := push
	respFlagged.StateFlags = ads.StateFlagResponse
	r.handleFrame(srvAc, respFlagged, pushPay)
	hdr, payload = cliPc.nextFrame(t)
	if hdr.CmdId != ads.CmdDevNote || hdr.TargetPort != 30000 {
		t.Fatalf("response-flagged push = %+v, want delivered as push to port 30000", hdr)
	}
	if !bytes.Equal(payload, pushPay) {
		t.Fatalf("response-flagged push payload = %x, want %x", payload, pushPay)
	}

	// Pushes consumed no pending; ADD reply still arrives.
	resp := ads.Header{
		TargetNetId: testNetId,
		TargetPort:  30001,
		SourceNetId: testNetId,
		SourcePort:  851,
		CmdId:       ads.CmdAddDevNote,
		StateFlags:  ads.StateFlagResponse,
		InvokeId:    5,
		Length:      8,
	}
	r.handleFrame(srvAc, resp, []byte{0, 0, 0, 0, 1, 0, 0, 0})
	hdr, _ = cliPc.nextFrame(t)
	if hdr.CmdId != ads.CmdAddDevNote || hdr.TargetPort != 30000 || hdr.InvokeId != 5 {
		t.Fatalf("ADD response after pushes = %+v, want 0x06 to port 30000, invoke 5", hdr)
	}
}

// TestDeliverPushDropsNonClientTarget: push drops.
// Server/unknown targets drop; clients get pushes.
func TestDeliverPushDropsNonClientTarget(t *testing.T) {
	r := newTestRouter()

	cliAc, cliPc := newPipeConn()
	cliAc.port = 30001
	r.mu.Lock()
	_ = r.bindPort(30001, kindClient, cliAc, nil)
	r.mu.Unlock()

	srvAc, srvPc := newPipeConn()
	srvAc.port = 30000
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	pushPay := ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: 1,
		Samples:   []ads.DevNoteSample{{Handle: 42, Data: []byte{1}}},
	}})
	mkPush := func(targetPort uint16) ads.Header {
		return ads.Header{
			TargetNetId: testNetId,
			TargetPort:  targetPort,
			SourceNetId: testNetId,
			SourcePort:  851,
			CmdId:       ads.CmdDevNote,
			StateFlags:  ads.StateFlagRequest,
			InvokeId:    9,
			Length:      uint32(len(pushPay)),
		}
	}

	// Unknown target port: dropped.
	r.handleFrame(srvAc, mkPush(30099), pushPay)
	// Target is a server port: also dropped.
	r.handleFrame(srvAc, mkPush(851), pushPay)

	cliPc.mu.Lock()
	cliN := len(cliPc.writes)
	cliPc.mu.Unlock()
	srvPc.mu.Lock()
	srvN := len(srvPc.writes)
	srvPc.mu.Unlock()
	if cliN != 0 || srvN != 0 {
		t.Fatalf("drops wrote frames: client %d, server %d, want 0/0", cliN, srvN)
	}

	// Unclaimed client conn: push delivered unchanged.
	r.handleFrame(srvAc, mkPush(30001), pushPay)
	hdr, payload := cliPc.nextFrame(t)
	if hdr.TargetPort != 30001 || hdr.CmdId != ads.CmdDevNote {
		t.Fatalf("unclaimed-client push = %+v, want internal port 30001 unchanged", hdr)
	}
	if !bytes.Equal(payload, pushPay) {
		t.Fatalf("unclaimed-client payload = %x, want %x", payload, pushPay)
	}
}

// TestDelRouteRefcount: refcount semantics.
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

// TestConnCloseReleasesPort: close releases ports.
// The pool port is bound at accept, before frames.
func TestConnCloseReleasesPort(t *testing.T) {
	r := newTestRouter()
	a, b := net.Pipe()
	go r.serveConn(a)

	// Wait for serveConn to bind the pool port at accept.
	deadline := time.Now().Add(2 * time.Second)
	bound := false
	for time.Now().Before(deadline) {
		r.mu.Lock()
		p := r.portOf(30000)
		r.mu.Unlock()
		if p != nil {
			bound = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !bound {
		t.Fatal("port 30000 not bound after accept")
	}

	// Closing the peer ends serveConn; port released.
	b.Close()

	for time.Now().Before(deadline) {
		r.mu.Lock()
		p := r.portOf(30000)
		r.mu.Unlock()
		if p == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("port 30000 not released after conn close")
}

// TestReapPending: reaper drops stale, keeps fresh.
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

// TestDeliverPushRejectsClientSource: H4 guard.
// Client-originated pushes are dropped.
func TestDeliverPushRejectsClientSource(t *testing.T) {
	r := newTestRouter()

	// Attacker client connection
	cliAc, _ := newPipeConn()
	cliAc.port = 30001
	r.mu.Lock()
	_ = r.bindPort(30001, kindClient, cliAc, nil)
	r.mu.Unlock()

	// Victim client connection
	victimAc, victimPc := newPipeConn()
	victimAc.port = 30002
	r.mu.Lock()
	_ = r.bindPort(30002, kindClient, victimAc, nil)
	victimAc.claimedPort = 30002
	r.mu.Unlock()

	pushPay := []byte{0x01, 0x02, 0x03, 0x04}
	hdr := ads.Header{
		CmdId:      ads.CmdDevNote,
		TargetPort: 30002,
	}

	// Attacker tries to push to victim
	r.handleFrame(cliAc, hdr, pushPay)

	// Victim should have received nothing
	victimPc.mu.Lock()
	n := len(victimPc.writes)
	victimPc.mu.Unlock()
	if n != 0 {
		t.Fatalf("victim received %d frames from client source, want 0", n)
	}
}

// TestDeliverPushRejectsForeignNetId: H4 guard.
// Foreign TargetNetId drops; server source ok.
func TestDeliverPushRejectsForeignNetId(t *testing.T) {
	r := newTestRouter()

	// Victim client connection.
	victimAc, victimPc := newPipeConn()
	victimAc.port = 30002
	r.mu.Lock()
	_ = r.bindPort(30002, kindClient, victimAc, nil)
	victimAc.claimedPort = 30002
	r.mu.Unlock()

	// Valid server source: only TargetNetId can drop.
	srvAc, _ := newPipeConn()
	srvAc.port = 30000
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	pushPay := ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: 1,
		Samples:   []ads.DevNoteSample{{Handle: 42, Data: []byte{1}}},
	}})
	hdr := ads.Header{
		TargetNetId: ads.NetId{10, 0, 0, 0, 1, 1}, // not this router's NetId
		TargetPort:  30002,
		SourceNetId: testNetId,
		SourcePort:  851,
		CmdId:       ads.CmdDevNote,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    9,
		Length:      uint32(len(pushPay)),
	}
	r.handleFrame(srvAc, hdr, pushPay)

	victimPc.mu.Lock()
	n := len(victimPc.writes)
	victimPc.mu.Unlock()
	if n != 0 {
		t.Fatalf("victim received %d frames with foreign TargetNetId, want 0", n)
	}

	// Sanity: same push with this NetId is delivered.
	hdr.TargetNetId = testNetId
	r.handleFrame(srvAc, hdr, pushPay)
	gotHdr, _ := victimPc.nextFrame(t)
	if gotHdr.CmdId != ads.CmdDevNote || gotHdr.TargetPort != 30002 {
		t.Fatalf("delivered push = %+v, want 0x08 to port 30002", gotHdr)
	}
}

// TestHandleFrameRejectsPortZeroConn: port-0 guard.
// Port-0 conns get an error, not a dispatch.
func TestHandleFrameRejectsPortZeroConn(t *testing.T) {
	r := newTestRouter()

	// A conn without a port, never in the port table.
	ac, pc := newPipeConn()

	// Port-0 frame rejected, not dispatched.
	req := requestHeader(ads.CmdRead, 2, testNetId, 851, 30000, nil)
	r.handleFrame(ac, req, nil)

	hdr, _ := pc.nextFrame(t)
	if hdr.ErrorCode != ads.ErrPortNotRegistered.Code {
		t.Fatalf("data frame from port-0 conn: error code = 0x%04X, want 0x%04X",
			hdr.ErrorCode, ads.ErrPortNotRegistered.Code)
	}
	if hdr.TargetPort != 30000 || hdr.InvokeId != 2 {
		t.Fatalf("error response = %+v, want target 30000 invoke 2", hdr)
	}
}

// TestHandleFrameRouteConnExempt: guard exemption.
// Route conns keep reaching the pending table.
func TestHandleFrameRouteConnExempt(t *testing.T) {
	r := newTestRouter()

	cliAc, cliPc := newPipeConn()
	cliAc.port = 30001
	cliAc.claimedPort = 30000

	// Pending forwarded request keyed on port 0.
	r.mu.Lock()
	r.pending[pendingKey{port: 0, invokeId: 6}] = &pendingReq{
		conn:       cliAc,
		clientPort: 30000,
		deadline:   time.Now().Add(time.Minute),
	}
	r.mu.Unlock()

	routeAc, routePc := newPipeConn()
	routeAc.isRoute = true // route conns run port 0

	resp := ads.Header{
		TargetNetId: testNetId,
		TargetPort:  0,
		SourceNetId: remoteNetId,
		SourcePort:  851,
		CmdId:       ads.CmdRead,
		StateFlags:  ads.StateFlagResponse,
		InvokeId:    6,
		Length:      4, // not rewritten; must stay self-consistent.
	}
	r.handleFrame(routeAc, resp, []byte("pong"))

	// Client gets the reply; route conn gets no error.
	hdr, payload := cliPc.nextFrame(t)
	if hdr.TargetPort != 30000 || hdr.InvokeId != 6 {
		t.Fatalf("delivered = %+v, want re-addressed to 30000 invoke 6", hdr)
	}
	if string(payload) != "pong" {
		t.Fatalf("delivered payload = %q, want pong", payload)
	}
	routePc.mu.Lock()
	n := len(routePc.writes)
	routePc.mu.Unlock()
	if n != 0 {
		t.Fatalf("route conn received %d frames, want 0 (guard must not reject it)", n)
	}
}

// TestDispatchLocalhostAlias: local alias dispatch.
// The alias resolves locally, whatever the NetId.
func TestDispatchLocalhostAlias(t *testing.T) {
	r := newTestRouter() // NetId 192.168.1.20.1.1, NOT the localhost alias
	h := &fakeHandler{respPay: []byte("pong")}
	ac, pc := newPipeConn()
	ac.port = 30000

	r.mu.Lock()
	err := r.bindPort(851, kindServer, ac, h)
	r.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	req := requestHeader(ads.CmdRead, 7, ads.NetIdLocalhost, 851, 30000, []byte("request-data"))
	r.handleFrame(ac, req, []byte("request-data"))

	hdr, payload := pc.nextFrame(t)
	if hdr.ErrorCode != 0 || string(payload) != "pong" {
		t.Fatalf("response = %+v %q, want ok pong", hdr, payload)
	}
	if h.callCount != 1 {
		t.Fatalf("handler calls = %d, want 1 (alias must dispatch locally)", h.callCount)
	}
}

// The localhost alias never crosses a route.
// Route conns get missing-route, not local dispatch.
func TestDispatchLocalhostAliasFromRouteRejected(t *testing.T) {
	r := newTestRouter()
	h := &fakeHandler{respPay: []byte("pong")}
	ac, _ := newPipeConn()
	ac.port = 30000

	r.mu.Lock()
	_ = r.bindPort(851, kindServer, ac, h)
	r.mu.Unlock()

	routeAc, routePc := newPipeConn()
	routeAc.isRoute = true

	req := requestHeader(ads.CmdRead, 7, ads.NetIdLocalhost, 851, 0, []byte("request-data"))
	r.handleFrame(routeAc, req, []byte("request-data"))

	hdr, _ := routePc.nextFrame(t)
	if hdr.ErrorCode != ads.ErrMissingRoute.Code {
		t.Fatalf("error code = 0x%04X, want 0x%04X (missing route)",
			hdr.ErrorCode, ads.ErrMissingRoute.Code)
	}
	if h.callCount != 0 {
		t.Fatalf("handler calls = %d, want 0 (alias must not dispatch locally from a route conn)",
			h.callCount)
	}
}

// TestDeliverPushLocalhostAlias: push-side alias.
// Local servers may push to it; routes may not.
func TestDeliverPushLocalhostAlias(t *testing.T) {
	r := newTestRouter()

	// Victim client connection.
	victimAc, victimPc := newPipeConn()
	victimAc.port = 30002
	r.mu.Lock()
	_ = r.bindPort(30002, kindClient, victimAc, nil)
	victimAc.claimedPort = 30002
	r.mu.Unlock()

	// Valid server source: only TargetNetId can drop.
	srvAc, _ := newPipeConn()
	srvAc.port = 30000
	r.mu.Lock()
	_ = r.bindPort(851, kindServer, srvAc, nil)
	r.mu.Unlock()

	pushPay := ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: 1,
		Samples:   []ads.DevNoteSample{{Handle: 42, Data: []byte{1}}},
	}})
	mkHdr := func() ads.Header {
		return ads.Header{
			TargetNetId: ads.NetIdLocalhost,
			TargetPort:  30002,
			SourceNetId: testNetId,
			SourcePort:  851,
			CmdId:       ads.CmdDevNote,
			StateFlags:  ads.StateFlagRequest,
			InvokeId:    9,
			Length:      uint32(len(pushPay)),
		}
	}

	// Local server pushing to the alias: delivered.
	r.handleFrame(srvAc, mkHdr(), pushPay)
	gotHdr, _ := victimPc.nextFrame(t)
	if gotHdr.CmdId != ads.CmdDevNote || gotHdr.TargetPort != 30002 {
		t.Fatalf("delivered push = %+v, want 0x08 to port 30002", gotHdr)
	}

	// Route conn pushing to the alias: dropped.
	routeAc, routePc := newPipeConn()
	routeAc.isRoute = true
	r.handleFrame(routeAc, mkHdr(), pushPay)

	routePc.mu.Lock()
	n := len(routePc.writes)
	routePc.mu.Unlock()
	if n != 0 {
		t.Fatalf("route conn received %d frames, want 0 (push alias must not cross routes)", n)
	}
	victimPc.mu.Lock()
	n = len(victimPc.writes)
	victimPc.mu.Unlock()
	if n != 0 {
		t.Fatalf("victim received %d extra frames, want 0", n)
	}
}
