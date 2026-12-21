package router

import (
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
)

// waitReady polls until the router's listener is up and returns its address.
func waitReady(t *testing.T, r *Router) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a := r.Addr(); a != "" {
			return a
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("router listener did not come up")
	return ""
}

// startRouter runs ListenAndServe in the background and waits for readiness.
func startRouter(t *testing.T, netId ads.NetId) *Router {
	t.Helper()
	r := NewRouter(netId, "127.0.0.1:0")
	go r.ListenAndServe()
	t.Cleanup(func() { r.Close() })
	waitReady(t, r)
	return r
}

// startServer registers a config port with the router over the wire and runs
// a responder goroutine on that conn: every request frame is answered with
// a "pong" payload (the out-of-process server model).
func startServer(t *testing.T, r *Router, port uint16) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", r.Addr())
	if err != nil {
		t.Fatalf("server dial: %v", err)
	}
	t.Cleanup(func() { c.Close() })

	payload := ads.RegisterPortRequest{NetId: r.NetId(), Port: port}.Encode()
	req := requestHeader(ads.CmdRegisterPort, 1, r.NetId(), 0, 0, payload)
	if _, err := c.Write(ads.EncodeFrame(req, payload)); err != nil {
		t.Fatalf("server register write: %v", err)
	}
	hdr, resp := readFrame(t, c)
	if hdr.CmdId != ads.CmdRegisterPort || hdr.StateFlags != ads.StateFlagResponse {
		t.Fatalf("register response = %+v", hdr)
	}
	rr, err := ads.ParseResultResponse(resp)
	if err != nil || rr.Result != 0 {
		t.Fatalf("register result = %+v, %v; want 0", rr, err)
	}

	go func() {
		for {
			h, _, err := ads.DecodeFrame(c)
			if err != nil {
				return
			}
			resp := ads.Header{
				TargetNetId: h.SourceNetId,
				TargetPort:  h.SourcePort,
				SourceNetId: r.NetId(),
				SourcePort:  port,
				CmdId:       h.CmdId,
				StateFlags:  ads.StateFlagResponse,
				InvokeId:    h.InvokeId,
				Length:      4,
			}
			if _, err := c.Write(ads.EncodeFrame(resp, []byte("pong"))); err != nil {
				return
			}
		}
	}()
	return c
}

// openClientPort dials the router and opens a client port via the control
// plane, returning the conn and the assigned port.
func openClientPort(t *testing.T, r *Router) (net.Conn, uint16) {
	t.Helper()
	c, err := net.Dial("tcp", r.Addr())
	if err != nil {
		t.Fatalf("client dial: %v", err)
	}
	t.Cleanup(func() { c.Close() })

	openPay := ads.OpenPortRequest{NetId: r.NetId()}.Encode()
	req := requestHeader(ads.CmdOpenPort, 1, r.NetId(), 0, 0, openPay)
	if _, err := c.Write(ads.EncodeFrame(req, openPay)); err != nil {
		t.Fatalf("open port write: %v", err)
	}
	_, resp := readFrame(t, c)
	or, err := ads.ParseOpenPortResponse(resp)
	if err != nil || or.Result != 0 {
		t.Fatalf("open port result = %+v, %v; want 0", or, err)
	}
	return c, or.Port
}

// sendRequest writes one request frame on c.
func sendRequest(t *testing.T, c net.Conn, hdr ads.Header, payload []byte) {
	t.Helper()
	if _, err := c.Write(ads.EncodeFrame(hdr, payload)); err != nil {
		t.Fatalf("request write: %v", err)
	}
}

// TestIntegrationSingleRouter walks the full localhost path: client conn →
// router → out-of-process server conn → response back to the client.
func TestIntegrationSingleRouter(t *testing.T) {
	r := startRouter(t, testNetId)
	startServer(t, r, 851)

	cli, port := openClientPort(t, r)

	req := requestHeader(ads.CmdRead, 42, testNetId, 851, port, []byte("read-this"))
	sendRequest(t, cli, req, []byte("read-this"))

	hdr, payload := readFrame(t, cli)
	if hdr.StateFlags != ads.StateFlagResponse {
		t.Fatalf("response state flags = 0x%04X", hdr.StateFlags)
	}
	if hdr.InvokeId != 42 || hdr.ErrorCode != 0 {
		t.Fatalf("response header = %+v", hdr)
	}
	if hdr.TargetPort != port || hdr.SourcePort != 851 {
		t.Fatalf("response ports = %d→%d, want %d→851", hdr.SourcePort, hdr.TargetPort, port)
	}
	if string(payload) != "pong" {
		t.Fatalf("response payload = %q, want %q", payload, "pong")
	}
}

// TestIntegrationInProcessHandler checks the in-process flavour: a Go
// FrameHandler bound to a local port answers requests synchronously.
func TestIntegrationInProcessHandler(t *testing.T) {
	r := startRouter(t, testNetId)

	h := &fakeHandler{respPay: []byte("in-process")}
	dummy, dummyPeer := pipePair()
	defer dummyPeer.Close()
	r.mu.Lock()
	err := r.bindPort(851, kindServer, &amsConn{Conn: dummy}, h)
	r.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	cli, port := openClientPort(t, r)
	req := requestHeader(ads.CmdRead, 9, testNetId, 851, port, nil)
	sendRequest(t, cli, req, nil)

	hdr, payload := readFrame(t, cli)
	if hdr.ErrorCode != 0 || hdr.InvokeId != 9 {
		t.Fatalf("response header = %+v", hdr)
	}
	if string(payload) != "in-process" {
		t.Fatalf("response payload = %q", payload)
	}
	if h.callCount != 1 {
		t.Fatalf("handler calls = %d, want 1", h.callCount)
	}
}

// TestIntegrationTwoRouters is the milestone-3 slice: a client on router A
// reads a symbol served by router B's server; frames hop A → B → back.
func TestIntegrationTwoRouters(t *testing.T) {
	a := startRouter(t, testNetId)
	b := startRouter(t, remoteNetId)

	startServer(t, b, 851) // B's server registers with B
	if err := a.AddRoute(remoteNetId, b.Addr()); err != nil {
		t.Fatalf("A.AddRoute(B): %v", err)
	}

	cli, port := openClientPort(t, a)
	req := requestHeader(ads.CmdRead, 77, remoteNetId, 851, port, []byte("cross-router"))
	sendRequest(t, cli, req, []byte("cross-router"))

	hdr, payload := readFrame(t, cli)
	if hdr.ErrorCode != 0 || hdr.InvokeId != 77 {
		t.Fatalf("response header = %+v", hdr)
	}
	if hdr.SourceNetId != remoteNetId || hdr.SourcePort != 851 {
		t.Fatalf("response source = %s:%d, want %s:851", hdr.SourceNetId, hdr.SourcePort, remoteNetId)
	}
	if string(payload) != "pong" {
		t.Fatalf("response payload = %q, want %q", payload, "pong")
	}
}

// TestIntegrationClientPortReleased checks that closing the client conn
// releases its port for reuse (cleanup path over real TCP). The control
// plane reports the port serveConn allocated for the conn, so on a fresh
// router the first open deterministically yields 30000; the release/reuse
// assertions below are what matter.
func TestIntegrationClientPortReleased(t *testing.T) {
	r := startRouter(t, testNetId)

	cli, port := openClientPort(t, r)
	cli.Close()

	deadline := time.Now().Add(2 * time.Second)
	released := false
	for time.Now().Before(deadline) {
		r.mu.Lock()
		p := r.portOf(port)
		r.mu.Unlock()
		if p == nil {
			released = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !released {
		t.Fatalf("client port %d not released after conn close", port)
	}

	cli2, port2 := openClientPort(t, r)
	if port2 != port {
		t.Fatalf("reused client port = %d, want %d", port2, port)
	}
	cli2.Close()
}
