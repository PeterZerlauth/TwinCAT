package router

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestHandleFrameSendOnlyRefuses: a request arriving on
// a send-only route conn is answered with an error.
func TestHandleFrameSendOnlyRefuses(t *testing.T) {
	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	peer, srcConn := net.Pipe()
	defer peer.Close()
	ac := &amsConn{Conn: srcConn, isRoute: true, sendOnly: true}

	req := requestHeader(ads.CmdRead, 7, remoteNetId, 851, 30000, []byte("x"))
	go r.handleFrame(ac, req, []byte("x"))

	peer.SetDeadline(time.Now().Add(3 * time.Second))
	hdr, _, err := ads.DecodeFrame(peer)
	if err != nil {
		t.Fatalf("read refusal: %v", err)
	}
	if hdr.ErrorCode != ads.ErrorCode(ads.ErrAccessDeniedGlobal) {
		t.Errorf("error code = 0x%04X, want 0x%04X",
			hdr.ErrorCode, ads.ErrorCode(ads.ErrAccessDeniedGlobal))
	}
	if hdr.StateFlags != ads.StateFlagResponse || hdr.InvokeId != 7 {
		t.Errorf("header = %+v, want a response for invoke 7", hdr)
	}
}

// TestHandleFrameSendOnlyPassesResponses: responses and
// pushes are not refused on a send-only route conn.
func TestHandleFrameSendOnlyPassesResponses(t *testing.T) {
	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	peer, srcConn := net.Pipe()
	defer peer.Close()
	ac := &amsConn{Conn: srcConn, isRoute: true, sendOnly: true}

	// A response frame matches no pending: nothing goes out.
	resp := requestHeader(ads.CmdRead, 8, testNetId, 851, 30000, nil)
	resp.StateFlags = ads.StateFlagResponse
	go r.handleFrame(ac, resp, nil)
	peer.SetDeadline(time.Now().Add(150 * time.Millisecond))
	if _, _, err := ads.DecodeFrame(peer); err == nil {
		t.Fatal("response on send-only conn produced a frame; want none")
	}

	// A push frame targets no registered port: nothing goes out.
	push := requestHeader(ads.CmdDevNote, 9, testNetId, 851, 30000, nil)
	go r.handleFrame(ac, push, nil)
	if _, _, err := ads.DecodeFrame(peer); err == nil {
		t.Fatal("push on send-only conn produced a frame; want none")
	}
}

// TestAddRouteUnidirectionalFlag: the flag reaches the
// dialed conn; re-adding bidirectional is rejected.
func TestAddRouteUnidirectionalFlag(t *testing.T) {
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
			_ = c // held open: the route conn stays up
		}
	}()

	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	if err := r.AddRouteUnidirectional(remoteNetId, ln.Addr().String(), nil); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	rt := r.routes[remoteNetId]
	r.mu.Unlock()
	if rt == nil {
		t.Fatal("route missing after AddRouteUnidirectional")
	}
	if !rt.unidirectional {
		t.Error("route.unidirectional = false, want true")
	}
	if rt.conn == nil {
		t.Fatal("route conn = nil; want the fake gateway dialed")
	}
	if !rt.conn.sendOnly {
		t.Error("dialed conn sendOnly = false, want true")
	}

	// A bidirectional re-add of the same NetId is refused.
	err = r.AddRoute(remoteNetId, ln.Addr().String())
	if err == nil || !strings.Contains(err.Error(), "Unidirectional") {
		t.Fatalf("AddRoute err = %v, want the Unidirectional mismatch", err)
	}
}

// TestUnidirectionalRouteRefusesInbound: a request frame
// arriving on the send-only route conn is refused with
// ErrAccessDeniedGlobal written back over the wire.
// A fake peer stands in for a remote router that forwards
// requests over the route socket (Go peers only send
// responses/pushes back, so they cannot exercise this).
func TestUnidirectionalRouteRefusesInbound(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conns := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		conns <- c
	}()

	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	if err := r.AddRouteUnidirectional(remoteNetId, ln.Addr().String(), nil); err != nil {
		t.Fatalf("AddRouteUnidirectional: %v", err)
	}
	peer := <-conns
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(3 * time.Second))

	// The fake peer sends an ADS request over the route.
	req := ads.Header{
		SourceNetId: remoteNetId, SourcePort: 0,
		TargetNetId: testNetId, TargetPort: 852,
		CmdId: ads.CmdRead, InvokeId: 5,
	}
	if _, err := peer.Write(ads.EncodeFrame(req, nil)); err != nil {
		t.Fatal(err)
	}

	hdr, _, err := ads.DecodeFrame(peer)
	if err != nil {
		t.Fatalf("read refusal: %v", err)
	}
	if hdr.ErrorCode != ads.ErrorCode(ads.ErrAccessDeniedGlobal) {
		t.Fatalf("error code = 0x%04X, want 0x%04X (refusal)",
			hdr.ErrorCode, ads.ErrorCode(ads.ErrAccessDeniedGlobal))
	}
	if hdr.InvokeId != 5 {
		t.Fatalf("invoke id = %d, want 5", hdr.InvokeId)
	}
}

// TestUnidirectionalRouteControl: without the flag the
// same two-router path succeeds with "pong".
func TestUnidirectionalRouteControl(t *testing.T) {
	B := startRouter(t, remoteNetId)
	startServer(t, B, 851)
	A := startRouter(t, testNetId)
	startServer(t, A, 852)

	if err := B.AddRoute(testNetId, A.Address()); err != nil {
		t.Fatal(err)
	}

	cli, port := openClientPort(t, B)
	req := ads.Header{
		SourceNetId: remoteNetId, SourcePort: port,
		TargetNetId: testNetId, TargetPort: 852,
		CmdId: ads.CmdRead, InvokeId: 6,
	}
	sendRequest(t, cli, req, nil)

	hdr, payload := readFrame(t, cli)
	if hdr.ErrorCode != 0 {
		t.Fatalf("error code = 0x%04X, want 0", hdr.ErrorCode)
	}
	if string(payload) != "pong" {
		t.Fatalf("payload = %q, want %q", payload, "pong")
	}
}
