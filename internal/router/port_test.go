package router

import (
	"bytes"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// Test netIds used across the router tests.
var (
	testNetId   = ads.NetId{192, 168, 1, 20, 1, 1}
	remoteNetId = ads.NetId{192, 168, 1, 21, 1, 1}
)

// newTestRouter returns a non-listening router.
func newTestRouter() *Router {
	return NewRouterWithNetId(testNetId, "")
}

// pipeConn is a net.Conn double that buffers writes.
// net.Pipe would deadlock synchronous test callers.
type pipeConn struct {
	net.Conn // embedded nil interface; only Write is used
	mu       sync.Mutex
	writes   [][]byte
}

// newPipeConn returns a router amsConn and its double.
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

// nextFrame decodes and removes the next frame.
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

// readFrame decodes one frame, failing on error.
func readFrame(t *testing.T, r io.Reader) (ads.Header, []byte) {
	t.Helper()
	hdr, payload, err := ads.DecodeFrame(r)
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	return hdr, payload
}

// requestHeader builds a request header for tests.
// Length field is synced to the payload length.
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

// TestAllocatePortFirstFree: first free slot, reuse.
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

// TestAllocatePortExhausted: full pool errors.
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

// TestPortConnectHandshake: dial, request, response.
// Client gets the NetId and a client pool port.
func TestPortConnectHandshake(t *testing.T) {
	r := startRouter(t, testNetId)

	c, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))

	if _, err := c.Write(ads.EncodePortConnectRequest()); err != nil {
		t.Fatalf("write PortConnect request: %v", err)
	}
	buf := make([]byte, ads.PortConnectResponseSize)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatalf("read PortConnect response: %v", err)
	}
	netId, port, err := ads.ParsePortConnectResponse(buf)
	if err != nil {
		t.Fatalf("parse PortConnect response: %v", err)
	}
	if netId != testNetId {
		t.Fatalf("router NetId = %v, want %v", netId, testNetId)
	}
	if port < ads.PortBase || port >= ads.PortBase+ads.NumPortsMax {
		t.Fatalf("port = %d, want one in %d..%d", port,
			ads.PortBase, ads.PortBase+ads.NumPortsMax-1)
	}

	r.mu.Lock()
	p := r.portOf(port)
	r.mu.Unlock()
	if p == nil || p.kind != kindClient {
		t.Fatalf("port %d not bound as client port: %+v", port, p)
	}
}

// TestPortConnectNotUnsolicited: silence on accept.
// The response only follows an actual request.
func TestPortConnectNotUnsolicited(t *testing.T) {
	r := startRouter(t, testNetId)

	c, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer c.Close()

	// No request sent: the router must stay silent.
	c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if n, err := c.Read(make([]byte, 1)); err == nil {
		t.Fatalf("router sent %d unsolicited byte(s) on accept", n)
	} else {
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Fatalf("read on idle conn = %v, want a timeout", err)
		}
	}

	// After the request, the 14-byte response arrives.
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Write(ads.EncodePortConnectRequest()); err != nil {
		t.Fatalf("write PortConnect request: %v", err)
	}
	buf := make([]byte, ads.PortConnectResponseSize)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatalf("read PortConnect response: %v", err)
	}
	if _, _, err := ads.ParsePortConnectResponse(buf); err != nil {
		t.Fatalf("parse PortConnect response: %v", err)
	}
}

// TestRegisterPortControl: CmdRegisterPort cases.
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

	// Port 0 registers the conn as a client.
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

	// Registering again with Port 0 is idempotent.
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

// TestAdsLibStyleSourcePortPreserved: no handshake.
// Raw AoE frames work; responses keep SourcePort.
func TestAdsLibStyleSourcePortPreserved(t *testing.T) {
	r := startRouter(t, testNetId)
	startServer(t, r, 851)

	c, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))

	// No handshake: self-chosen port on plain AoE frames.
	const srcPort = uint16(30055)
	payload := []byte("adslib-read")
	req := requestHeader(ads.CmdRead, 5, testNetId, 851, srcPort, payload)
	if _, err := c.Write(ads.EncodeFrame(req, payload)); err != nil {
		t.Fatalf("request write: %v", err)
	}

	// AoE decode proves no unsolicited PortConnect blob.
	hdr, resp := readFrame(t, c)
	if hdr.StateFlags != ads.StateFlagResponse || hdr.InvokeId != 5 || hdr.ErrorCode != 0 {
		t.Fatalf("response header = %+v", hdr)
	}
	if hdr.TargetPort != srcPort {
		t.Fatalf("response TargetPort = %d, want the client's claimed %d",
			hdr.TargetPort, srcPort)
	}
	if hdr.SourcePort != 851 {
		t.Fatalf("response SourcePort = %d, want 851", hdr.SourcePort)
	}
	if string(resp) != "pong" {
		t.Fatalf("response payload = %q, want %q", resp, "pong")
	}
}

// TestPlainFirstFrameNotPortConnect: no misread.
// A plain AoE first frame gets a normal AoE reply.
func TestPlainFirstFrameNotPortConnect(t *testing.T) {
	r := startRouter(t, testNetId)

	c, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))

	// No server on 851: answer is ErrPortNotRegistered.
	payload := []byte("first-bytes")
	req := requestHeader(ads.CmdRead, 11, testNetId, 851, 30000, payload)
	if _, err := c.Write(ads.EncodeFrame(req, payload)); err != nil {
		t.Fatalf("request write: %v", err)
	}

	hdr, _ := readFrame(t, c)
	if hdr.CmdId != ads.CmdRead || hdr.InvokeId != 11 || hdr.StateFlags != ads.StateFlagResponse {
		t.Fatalf("response = %+v, want the AoE reply to the first frame", hdr)
	}
	if hdr.ErrorCode != ads.ErrPortNotRegistered.Code {
		t.Fatalf("error code = 0x%04X, want 0x%04X",
			hdr.ErrorCode, ads.ErrPortNotRegistered.Code)
	}
}

// TestServeConnPoolExhaustion: full pool, bare close.
// Inbound conn gets a TCP close, no error frame.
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

	// Conn closed: reads on the other end fail now.
	if _, err := b.Read(make([]byte, 1)); err == nil {
		t.Fatal("inbound conn still open after pool exhaustion")
	}
}
