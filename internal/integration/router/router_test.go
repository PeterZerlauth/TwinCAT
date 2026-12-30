// Pure-Go router tests: the Go router driven over real
// TCP; fixtures shared with the cxx-gated tests.
package integration

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
	"github.com/PeterZerlauth/TwinCAT/internal/router"
)

// routerNetIDStr is the Go router's AMS identity.
const routerNetIDStr = "192.168.100.10.1.1"

// startRouter runs a Go router on an ephemeral port;
// Start binds synchronously.
func startRouter(t *testing.T, netID ads.NetId) *router.Router {
	t.Helper()

	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })
	return r
}

// parseNetID parses a dotted NetId, failing on error.
func parseNetID(t *testing.T, s string) ads.NetId {
	t.Helper()
	id, err := ads.ParseNetId(s)
	if err != nil {
		t.Fatalf("parse netid %q: %v", s, err)
	}
	return id
}

// TestRouterResync verifies R6: after malformed frames
// the router resyncs and answers the next valid frame.
func TestRouterResync(t *testing.T) {
	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)

	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))

	// 1. Too-short frame: tcpLen 10 < 32, then junk.
	short := make([]byte, 6+10)
	binary.LittleEndian.PutUint32(short[2:6], 10)
	for i := 6; i < len(short); i++ {
		short[i] = 0xAA
	}
	if _, err := conn.Write(short); err != nil {
		t.Fatalf("write short frame: %v", err)
	}

	// 2. Full frame whose AoE Length lies (claims 100).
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

	// 3. Valid frame: must be answered after the resync.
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

// TestRouterOOMGuard checks oversize frames get EOF.
// The conn is dropped, not hung.
func TestRouterOOMGuard(t *testing.T) {
	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)

	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer conn.Close()

	// Declare a payload one byte over MaxFrameSize;
	// only the 6-byte TCP header is sent.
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
		// Router rejected the frame: expected.
	case isTimeout(err):
		t.Fatal("router kept the conn open after an oversize frame")
	default:
		t.Fatalf("read after oversize frame = %v, want EOF", err)
	}
}

// TestRouterPeerFailure: a route to a dead peer fails
// fast with ErrPortNotConnected, not a hang.
func TestRouterPeerFailure(t *testing.T) {
	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)

	// A socket closed immediately: dials get refused.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	deadAddr := ln.Addr().String()
	ln.Close()

	const deadNetIDStr = "192.168.100.30.1.1"
	deadNetID := parseNetID(t, deadNetIDStr)
	// AddRoute dials immediately; failure is expected,
	// the route stays registered.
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
	if hdr.ErrorCode != ads.ErrPortNotConnected.Code {
		t.Fatalf("error code = 0x%04X, want 0x%04X (dial refused)",
			hdr.ErrorCode, ads.ErrPortNotConnected.Code)
	}
	if hdr.InvokeId != 99 {
		t.Fatalf("invoke id = %d, want 99", hdr.InvokeId)
	}
}

func isTimeout(err error) bool {
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return true
	}
	return false
}
