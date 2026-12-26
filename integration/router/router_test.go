// Pure-Go router integration tests: the Go router driven over real TCP by
// Go code only — no C++ binaries needed, so these run in the default `go
// test ./...` pass on every job. The C++-driven router tests live in
// cpp_client_test.go (gated behind the "cxx" build tag) and share the
// fixtures in this file (startRouter, parseNetID, routerNetIDStr).
package integration

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/router"
)

// routerNetIDStr is the Go router's AMS identity in the integration tests.
const routerNetIDStr = "192.168.100.10.1.1"

// startRouter runs a Go router in-process on an ephemeral 127.0.0.1 port.
// Start binds synchronously, so the address is ready when it returns.
func startRouter(t *testing.T, netID ads.NetId) *router.Router {
	t.Helper()

	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })
	return r
}

// parseNetID parses a dotted NetId, failing the test on error.
func parseNetID(t *testing.T, s string) ads.NetId {
	t.Helper()
	id, err := ads.ParseNetId(s)
	if err != nil {
		t.Fatalf("parse netid %q: %v", s, err)
	}
	return id
}

// TestRouterResync verifies Requirement R6: after a malformed frame the
// router must resync on the next bytes and keep serving the same conn.
//
// Two malformed shapes are injected, each fully framed so the skip is
// deterministic (DecodeFrame consumes exactly 6+tcpLen bytes in both
// cases):
//
//  1. a frame too short to hold the AoE header (tcpLen < 32) — skipped
//     entirely;
//  2. a complete frame whose AoE Length disagrees with the TCP framing
//     length — the whole frame is skipped.
//
// A valid control frame follows; the test passes only if the router answers
// it, proving the reader resynced instead of wedging or misframing.
func TestRouterResync(t *testing.T) {
	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)

	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))

	// 1. Too-short frame: tcpLen = 10 < 32, followed by 10 junk bytes.
	short := make([]byte, 6+10)
	binary.LittleEndian.PutUint32(short[2:6], 10)
	for i := 6; i < len(short); i++ {
		short[i] = 0xAA
	}
	if _, err := conn.Write(short); err != nil {
		t.Fatalf("write short frame: %v", err)
	}

	// 2. Complete frame with a lying AoE Length: tcpLen says 42 (32+10) but
	// the header claims a 100-byte payload.
	h := ads.Header{
		SourceNetId: routerNetID,
		SourcePort:  30000,
		CmdId:       ads.CmdRead,
		InvokeId:    1,
		Length:      100, // mismatch on purpose; EncodeFrame does not rewrite it
	}
	if _, err := conn.Write(ads.EncodeFrame(h, make([]byte, 10))); err != nil {
		t.Fatalf("write mismatched frame: %v", err)
	}

	// 3. Valid control frame: must be answered after the resync. Port 0
	// registers this conn as a client (it already owns its accept-time
	// pool port), answered with a ResultResponse.
	zeroPay := ads.RegisterPortRequest{NetId: routerNetID, Port: 0}.Encode()
	req := ads.Header{
		SourceNetId: routerNetID,
		SourcePort:  30000,
		CmdId:       ads.CmdRegisterPort,
		InvokeId:    77,
		Length:      uint32(len(zeroPay)),
	}
	if _, err := conn.Write(ads.EncodeFrame(req, zeroPay)); err != nil {
		t.Fatalf("write valid frame: %v", err)
	}

	hdr, payload, err := ads.DecodeFrame(conn)
	if err != nil {
		t.Fatalf("router did not answer the valid frame after resync: %v", err)
	}
	if hdr.CmdId != ads.CmdRegisterPort || hdr.InvokeId != 77 || hdr.StateFlags != ads.StateFlagResponse {
		t.Fatalf("first answered frame = %+v, want the response to invoke 77", hdr)
	}
	rr, err := ads.ParseResultResponse(payload)
	if err != nil || rr.Result != 0 {
		t.Fatalf("register response = %+v, %v; want result 0", rr, err)
	}
}

// TestRouterOOMGuard verifies the router rejects frames declaring more than
// MaxFrameSize: it must refuse the frame before allocating anything and drop
// the conn, so the client sees a clean EOF — not a hang, not a partial read.
func TestRouterOOMGuard(t *testing.T) {
	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)

	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer conn.Close()

	// Declare a payload one byte over MaxFrameSize. Only the 6-byte TCP
	// header is sent; the router must refuse on the declared length alone.
	buf := make([]byte, 6)
	binary.LittleEndian.PutUint32(buf[2:6], uint32(ads.HeaderSize+ads.MaxFrameSize+1))
	if _, err := conn.Write(buf); err != nil {
		t.Fatalf("write giant length: %v", err)
	}

	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	one := make([]byte, 1)
	_, err = conn.Read(one)
	switch {
	case err == nil:
		t.Fatal("router sent data after an oversize frame")
	case errors.Is(err, io.EOF):
		// Router rejected the frame and closed the conn: expected.
	case isTimeout(err):
		t.Fatal("router kept the conn open after an oversize frame")
	default:
		t.Fatalf("read after oversize frame = %v, want EOF", err)
	}
}

// TestRouterPeerFailure covers the route-exists-but-peer-dead case: a route
// is registered for a NetId whose gateway is already gone (the no-route case
// is TestCppClientMissingRoute in the cxx-gated file). The router's re-dial
// must fail fast and the client must get an ErrMissingRoute error response
// promptly — not a hang.
func TestRouterPeerFailure(t *testing.T) {
	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)

	// A listening socket that is closed immediately: the gateway address is
	// valid syntax but nothing is behind it, so every dial gets refused.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	deadAddr := ln.Addr().String()
	ln.Close()

	const deadNetIDStr = "192.168.100.30.1.1"
	deadNetID := parseNetID(t, deadNetIDStr)
	// AddRoute dials immediately; the failure is expected and not fatal —
	// the route stays registered and the dispatcher re-dials on first use.
	_ = r.AddRoute(deadNetID, deadAddr)

	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))

	// A read addressed at the dead peer.
	req := ads.Header{
		TargetNetId: deadNetID,
		TargetPort:  851,
		SourceNetId: routerNetID,
		SourcePort:  30000,
		CmdId:       ads.CmdRead,
		InvokeId:    99,
		Length:      2,
	}
	if _, err := conn.Write(ads.EncodeFrame(req, []byte("go"))); err != nil {
		t.Fatalf("write request: %v", err)
	}

	hdr, _, err := ads.DecodeFrame(conn)
	if err != nil {
		t.Fatalf("no error response for dead peer (router hung?): %v", err)
	}
	if hdr.StateFlags != ads.StateFlagResponse {
		t.Fatalf("response state flags = 0x%04X, want a response", hdr.StateFlags)
	}
	if hdr.ErrorCode != uint32(ads.ErrMissingRoute.Code) {
		t.Fatalf("error code = 0x%04X, want 0x%04X (missing route)",
			hdr.ErrorCode, uint32(ads.ErrMissingRoute.Code))
	}
	if hdr.InvokeId != 99 {
		t.Fatalf("invoke id = %d, want 99", hdr.InvokeId)
	}
}

func isTimeout(err error) bool {
	if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		return true
	}
	return false
}
