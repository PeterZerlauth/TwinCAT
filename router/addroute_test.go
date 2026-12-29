package router

import (
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"log/slog"
)

// ADDROUTE tests: the UDP listener installs routes from
// AdsLib-shaped datagrams and replies per the wire spec.

// buildAddRouteRequest encodes an ADDROUTE datagram the
// way AdsLib's AddRemoteRoute does.
func buildAddRouteRequest(destNetId ads.NetId, addr, user, pass, route string) []byte {
	var b []byte
	u32 := func(v uint32) {
		var t [4]byte
		binary.LittleEndian.PutUint32(t[:], v)
		b = append(b, t[:]...)
	}
	u16 := func(v uint16) {
		var t [2]byte
		binary.LittleEndian.PutUint16(t[:], v)
		b = append(b, t[:]...)
	}
	tag := func(id uint16, data []byte) {
		u16(id)
		u16(uint16(len(data)))
		b = append(b, data...)
	}
	nul := func(s string) []byte { return append([]byte(s), 0) }

	u32(udpCookie)
	u32(0) // invokeId
	u32(udpSvcAddRoute)
	b = append(b, destNetId[:]...) // AmsAddr: netId + port 0
	b = append(b, 0, 0)
	u32(5) // tagCount
	tag(udpTagRouteName, nul(route))
	tag(udpTagNetId, destNetId[:])
	tag(udpTagUserName, nul(user))
	tag(udpTagPassword, nul(pass))
	tag(udpTagComputer, nul(addr))
	return b
}

// parseAddRouteReply checks the reply envelope and
// returns the error code from the error tag.
func parseAddRouteReply(t *testing.T, req, resp []byte) uint32 {
	t.Helper()
	if len(resp) != 32 {
		t.Fatalf("reply length = %d, want 32", len(resp))
	}
	if got := binary.LittleEndian.Uint32(resp[0:4]); got != udpCookie {
		t.Fatalf("reply cookie = %#x, want %#x", got, udpCookie)
	}
	if got := binary.LittleEndian.Uint32(resp[4:8]); got != 0 {
		t.Fatalf("reply invokeId = %d, want 0", got)
	}
	if got := binary.LittleEndian.Uint32(resp[8:12]); got != udpSvcAddRoute|udpSvcResponse {
		t.Fatalf("reply service = %#x, want %#x", got, udpSvcAddRoute|udpSvcResponse)
	}
	if !bytes.Equal(resp[12:20], req[12:20]) {
		t.Fatal("reply AmsAddr does not echo the request")
	}
	if got := binary.LittleEndian.Uint32(resp[20:24]); got != 1 {
		t.Fatalf("reply tagCount = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint16(resp[24:26]); got != udpTagError {
		t.Fatalf("reply tag id = %d, want %d", got, udpTagError)
	}
	if got := binary.LittleEndian.Uint16(resp[26:28]); got != 4 {
		t.Fatalf("reply tag len = %d, want 4", got)
	}
	return binary.LittleEndian.Uint32(resp[28:32])
}

// startAddRouteRouter starts a router with the UDP
// ADDROUTE listener on an ephemeral port plus a UDP
// client conn pointed at it.
func startAddRouteRouter(t *testing.T) (*Router, net.Conn) {
	t.Helper()
	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	r.EnableUDPAddRoute("127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { r.Stop() })
	if r.UDPAddRouteAddr() == "" {
		t.Fatal("UDPAddRouteAddr empty after Start")
	}
	c, err := net.Dial("udp", r.UDPAddRouteAddr())
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return r, c
}

// udpRoundTrip sends req on c and returns the reply.
func udpRoundTrip(t *testing.T, c net.Conn, req []byte) []byte {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Write(req); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp := make([]byte, 64)
	n, err := c.Read(resp)
	if err != nil {
		t.Fatalf("read reply: %v", err)
	}
	return resp[:n]
}

// TestUDPAddRouteInstallsRoute: a fresh ADDROUTE
// installs the route and answers code 0.
func TestUDPAddRouteInstallsRoute(t *testing.T) {
	r, c := startAddRouteRouter(t)
	req := buildAddRouteRequest(remoteNetId, "127.0.0.1", "admin", "secret", "")
	resp := udpRoundTrip(t, c, req)
	if code := parseAddRouteReply(t, req, resp); code != 0 {
		t.Fatalf("reply code = %d, want 0", code)
	}
	if got := r.RouteCount(); got != 1 {
		t.Fatalf("RouteCount = %d, want 1", got)
	}
	rt, err := r.routeFor(remoteNetId)
	if err != nil {
		t.Fatalf("routeFor: %v", err)
	}
	if rt.gateway != "127.0.0.1:48898" {
		t.Fatalf("gateway = %q, want 127.0.0.1:48898", rt.gateway)
	}
}

// TestUDPAddRouteRejectsConflict: a route that exists
// via a different gateway is rejected with code 4.
func TestUDPAddRouteRejectsConflict(t *testing.T) {
	r, c := startAddRouteRouter(t)
	// Pre-install via another gateway; the dial to :1
	// fails fast, the route stays registered.
	_ = r.AddRoute(remoteNetId, "127.0.0.1:1")

	req := buildAddRouteRequest(remoteNetId, "127.0.0.1", "admin", "", "")
	resp := udpRoundTrip(t, c, req)
	if code := parseAddRouteReply(t, req, resp); code != udpErrRejected {
		t.Fatalf("reply code = %d, want %d", code, udpErrRejected)
	}
	rt, err := r.routeFor(remoteNetId)
	if err != nil {
		t.Fatalf("routeFor: %v", err)
	}
	if rt.gateway != "127.0.0.1:1" {
		t.Fatalf("gateway = %q, want the original 127.0.0.1:1", rt.gateway)
	}
}

// TestUDPAddRouteSameGatewayOK: re-adding the route
// through the same gateway is a no-op success.
func TestUDPAddRouteSameGatewayOK(t *testing.T) {
	r, c := startAddRouteRouter(t)
	_ = r.AddRoute(remoteNetId, "127.0.0.1:1")

	req := buildAddRouteRequest(remoteNetId, "127.0.0.1:1", "admin", "", "")
	resp := udpRoundTrip(t, c, req)
	if code := parseAddRouteReply(t, req, resp); code != 0 {
		t.Fatalf("reply code = %d, want 0", code)
	}
	if got := r.RouteCount(); got != 1 {
		t.Fatalf("RouteCount = %d, want 1", got)
	}
}

// recPacketConn is a net.PacketConn double that records
// writes; only WriteTo is ever used by the handler.
type recPacketConn struct {
	net.PacketConn // embedded nil interface
	mu             sync.Mutex
	writes         [][]byte
}

func (c *recPacketConn) WriteTo(b []byte, _ net.Addr) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = append(c.writes, append([]byte(nil), b...))
	return len(b), nil
}

// TestUDPAddRouteLogging: off by default; on, the
// exchange is logged without the password. The handler
// runs synchronously so captureStderr sees its writes.
func TestUDPAddRouteLogging(t *testing.T) {
	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	ln := &recPacketConn{}
	req := buildAddRouteRequest(remoteNetId, "127.0.0.1", "admin", "s3cr3t", "rt1")

	quiet := captureStderr(t, func() { r.handleAddRoute(ln, req, &net.UDPAddr{}) })
	if quiet != "" {
		t.Fatalf("logging off but router wrote: %q", quiet)
	}

	r.Logging(slog.LevelDebug)
	loud := captureStderr(t, func() { r.handleAddRoute(ln, req, &net.UDPAddr{}) })
	for _, want := range []string{"[handleAddRoute]", remoteNetId.String(), "admin", "127.0.0.1"} {
		if !strings.Contains(loud, want) {
			t.Errorf("log missing %q; got: %s", want, loud)
		}
	}
	if strings.Contains(loud, "s3cr3t") {
		t.Error("password leaked into the log")
	}
	if len(ln.writes) != 2 {
		t.Fatalf("replies = %d, want 2 (one per request)", len(ln.writes))
	}
}

// TestUDPAddRouteBadCookieDropped: garbage cookies get
// no reply and install nothing.
func TestUDPAddRouteBadCookieDropped(t *testing.T) {
	r, c := startAddRouteRouter(t)
	req := buildAddRouteRequest(remoteNetId, "127.0.0.1", "admin", "", "")
	binary.LittleEndian.PutUint32(req[0:4], 0xDEADBEEF)
	_ = c.SetDeadline(time.Now().Add(300 * time.Millisecond))
	if _, err := c.Write(req); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 64)
	if _, err := c.Read(buf); err == nil {
		t.Fatal("router answered a bad-cookie datagram")
	}
	if got := r.RouteCount(); got != 0 {
		t.Fatalf("RouteCount = %d, want 0", got)
	}
}

// TestUDPAddRouteDisabledByDefault: no listener unless
// EnableUDPAddRoute was called.
func TestUDPAddRouteDisabledByDefault(t *testing.T) {
	r := NewRouterWithNetId(testNetId, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { r.Stop() })
	if got := r.UDPAddRouteAddr(); got != "" {
		t.Fatalf("UDPAddRouteAddr = %q, want empty", got)
	}
}
