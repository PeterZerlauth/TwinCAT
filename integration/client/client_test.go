// End-to-end tests that drive the Go ADS client through the Go router to
// the Go server — all in one test process, over real TCP:
//
//	client (Go) -> Go router (:ephemeral) -> Go server (port 851)
//
// Unlike the C++ client tests these always run (no external binary), and
// they are the milestone-2 exit check of roadmap.md: READ/WRITE of a symbol
// by name round-trips, error codes propagate, and the state/device-info
// commands work end to end.
package integration

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

const (
	// routerNetIDStr is the Go router's identity; the client learns it from
	// the OpenPort response and addresses the server's port under it.
	routerNetIDStr = "192.168.100.10.1.1"

	// serverPort is the AMS port the Go server registers (outside the
	// client pool, like a real PLC runtime).
	serverPort = 851

	serverName = "TESTSERVER"
)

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

// startGoServer creates a Go server with the fixed symbol layout the tests
// assume, registers it with the router on serverPort, and starts serving.
//
// The layout mirrors server testServer (server/handler_test.go) — handle 1
// MAIN.nCounter (DINT, writable, 42), handle 2 MAIN.byFlag (BOOL, writable,
// true), handle 3 MAIN.roConst (WORD, read-only, 0x0102 LE) — because
// handles are insertion-order and the tests assume them. Keep the two in
// sync.
func startGoServer(t *testing.T, r *router.Router) *server.Server {
	t.Helper()

	s := server.NewServer(serverName, serverPort)
	tbl := s.Table()
	add := func(name string, dataType uint32, value []byte, writable bool) {
		if _, err := tbl.Add(name, dataType, value, writable); err != nil {
			t.Fatalf("Add %s: %v", name, err)
		}
	}
	add("MAIN.nCounter", ads.DTDInt, []byte{42, 0, 0, 0}, true)
	add("MAIN.byFlag", ads.DTBool, []byte{1}, true)
	add("MAIN.roConst", ads.DTWord, []byte{0x02, 0x01}, false)

	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	t.Cleanup(func() { conn.Close() })

	// Register must finish before Serve starts: both read the same conn.
	if err := s.Register(conn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go func() { _ = s.Serve(conn) }()
	return s
}

// newTestClient dials the router through client.Dial and registers cleanup.
func newTestClient(t *testing.T, r *router.Router) *client.Client {
	t.Helper()

	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("client dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// serverAddr is the AMS address the tests address the Go server at.
func serverAddr(t *testing.T) ads.Addr {
	t.Helper()
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	return ads.Addr{NetId: netID, Port: serverPort}
}

func TestClientRoundTrip(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)
	dst := serverAddr(t)

	// The client's own address: router NetId + router-allocated pool port.
	addr := c.LocalAddr()
	if addr.NetId != netID {
		t.Errorf("client netId = %v, want router's %v", addr.NetId, netID)
	}
	if addr.Port < ads.PortBase || addr.Port >= ads.PortBase+ads.NumPortsMax {
		t.Errorf("client port = %d, want within pool [%d, %d)", addr.Port, ads.PortBase, ads.PortBase+ads.NumPortsMax)
	}

	// Device info and state.
	info, err := c.ReadDeviceInfo(dst)
	if err != nil {
		t.Fatalf("ReadDeviceInfo: %v", err)
	}
	if info.Name != serverName {
		t.Errorf("device name = %q, want %q", info.Name, serverName)
	}
	st, err := c.GetState(dst)
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	// The server flips CONFIG → RUN once registered with the router
	// (server.markRegistered, roadmap S1/S5), so a served server reports
	// StateRun here.
	if st.AdsState != ads.StateRun || st.DevState != 0 {
		t.Errorf("state = %+v, want {AdsState: %d, DevState: 0}", st, ads.StateRun)
	}

	// Handle resolution + raw read by handle.
	handle, err := c.GetHandle(dst, "MAIN.nCounter")
	if err != nil {
		t.Fatalf("GetHandle: %v", err)
	}
	if handle != 1 {
		t.Errorf("handle = %d, want 1 (insertion order)", handle)
	}
	data, err := c.ReadByHandle(dst, handle, 4)
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	if len(data) != 4 || data[0] != 42 {
		t.Errorf("read data = %v, want 42 LE", data)
	}

	// Read by name.
	data, err = c.ReadByName(dst, "MAIN.byFlag", 1)
	if err != nil {
		t.Fatalf("ReadByName: %v", err)
	}
	if len(data) != 1 || data[0] != 1 {
		t.Errorf("byFlag = %v, want true", data)
	}

	// Typed read (info fetched on first use, value decoded by data type).
	v, err := c.ReadTyped(dst, "MAIN.nCounter")
	if err != nil {
		t.Fatalf("ReadTyped: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("ReadTyped = %#v, want int32(42)", v)
	}

	// Write by value (encode + write by handle), then read it back.
	if err := c.WriteValue(dst, "MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("WriteValue: %v", err)
	}
	v, err = c.ReadTyped(dst, "MAIN.nCounter")
	if err != nil {
		t.Fatalf("ReadTyped after write: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Errorf("ReadTyped after write = %#v, want int32(7)", v)
	}

	// Write by name resolves name -> handle under the hood.
	if err := c.WriteByName(dst, "MAIN.byFlag", []byte{0}); err != nil {
		t.Fatalf("WriteByName: %v", err)
	}
	data, err = c.ReadByName(dst, "MAIN.byFlag", 1)
	if err != nil {
		t.Fatalf("ReadByName after write: %v", err)
	}
	if data[0] != 0 {
		t.Errorf("byFlag = %v, want false", data)
	}

	// Symbol listing and single-symbol info.
	entries, err := c.ListSymbols(dst)
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if len(entries) != 3 {
		t.Errorf("ListSymbols returned %d entries, want 3", len(entries))
	}
	entry, err := c.SymbolInfo(dst, "MAIN.roConst")
	if err != nil {
		t.Fatalf("SymbolInfo: %v", err)
	}
	if entry.DataType != ads.DTWord || entry.Size != 2 {
		t.Errorf("roConst info = {type: %#x, size: %d}, want {DTWord, 2}", entry.DataType, entry.Size)
	}

	// Release the handle; the server frees it and the cache forgets it.
	if err := c.ReleaseHandle(dst, handle); err != nil {
		t.Fatalf("ReleaseHandle: %v", err)
	}

	// State change round-trips.
	if err := c.SetState(dst, ads.StateRun, 0); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	st, err = c.GetState(dst)
	if err != nil {
		t.Fatalf("GetState after SetState: %v", err)
	}
	if st.AdsState != ads.StateRun {
		t.Errorf("state after SetState = %+v, want AdsState %d", st, ads.StateRun)
	}
	// Leave the server in its initial state for any later checks.
	if err := c.SetState(dst, ads.StateConfig, 0); err != nil {
		t.Fatalf("restore state: %v", err)
	}
}

func TestClientErrorPropagation(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)
	dst := serverAddr(t)

	// Unknown symbol -> server error in the payload Result.
	if _, err := c.GetHandle(dst, "MAIN.nope"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("GetHandle unknown: err = %v, want ErrSymbolNotFound", err)
	}
	if _, err := c.ReadByName(dst, "MAIN.nope", 4); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadByName unknown: err = %v, want ErrSymbolNotFound", err)
	}

	// Write to a read-only symbol -> ErrAccessDenied.
	if err := c.WriteByName(dst, "MAIN.roConst", []byte{0, 0}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("WriteByName read-only: err = %v, want ErrAccessDenied", err)
	}

	// Unregistered target port -> router error in the header ErrorCode.
	bad := ads.Addr{NetId: netID, Port: 9999}
	if _, err := c.ReadByHandle(bad, 1, 4); !errors.Is(err, ads.ErrPortNotRegistered) {
		t.Errorf("read unregistered port: err = %v, want ErrPortNotRegistered", err)
	}
}

func TestClientPortReopen(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)
	dst := serverAddr(t)

	first := c.LocalAddr().Port

	// Close the port, reopen it: the router allocates from the client pool
	// again (it may hand back the same number — the allocator takes the
	// lowest free port) and reads work. The client's handle cache is
	// cleared by ClosePort, so names re-resolve.
	if err := c.ClosePort(); err != nil {
		t.Fatalf("ClosePort: %v", err)
	}
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	second := c.LocalAddr().Port
	if second < ads.PortBase || second >= ads.PortBase+ads.NumPortsMax {
		t.Errorf("reopened port = %d (was %d), want a pool port", second, first)
	}

	data, err := c.ReadByName(dst, "MAIN.nCounter", 4)
	if err != nil {
		t.Fatalf("ReadByName after reopen: %v", err)
	}
	if data[0] != 42 {
		t.Errorf("read after reopen = %v, want 42", data)
	}
}

func TestClientNotificationsOnCha(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)
	dst := serverAddr(t)

	start := time.Now()
	h, ch, err := c.Notifications(dst, "MAIN.nCounter", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	if h == 0 {
		t.Fatal("Notifications returned handle 0")
	}

	// A write that changes the value pushes one sample.
	if err := c.WriteValue(dst, "MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("WriteValue: %v", err)
	}
	select {
	case s := <-ch:
		if s.Handle != h {
			t.Errorf("sample handle = %d, want %d", s.Handle, h)
		}
		if len(s.Value) != 4 || s.Value[0] != 7 {
			t.Errorf("sample value = %v, want 7 LE", s.Value)
		}
		if s.Timestamp.Before(start.Add(-time.Second)) {
			t.Errorf("sample timestamp %v predates registration %v", s.Timestamp, start)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ONCHA sample after changed write")
	}

	// Rewriting the same value changes nothing: no push.
	if err := c.WriteValue(dst, "MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("WriteValue same: %v", err)
	}
	select {
	case s := <-ch:
		t.Fatalf("unexpected sample on unchanged write: %+v", s)
	case <-time.After(300 * time.Millisecond):
	}

	// A different value pushes again.
	if err := c.WriteValue(dst, "MAIN.nCounter", int32(8)); err != nil {
		t.Fatalf("WriteValue 8: %v", err)
	}
	select {
	case s := <-ch:
		if len(s.Value) != 4 || s.Value[0] != 8 {
			t.Errorf("sample value = %v, want 8 LE", s.Value)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ONCHA sample after second changed write")
	}

	// DEL: the channel closes (no samples are in flight — every push
	// above was consumed, and the server pushes synchronously on the
	// writer's goroutine).
	if err := c.DelNotification(dst, h); err != nil {
		t.Fatalf("DelNotification: %v", err)
	}
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("channel still open after DEL")
		}
	case <-time.After(time.Second):
		t.Fatal("channel not closed after DEL")
	}
}

func TestClientNotificationsCycle(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)
	dst := serverAddr(t)

	h, ch, err := c.Notifications(dst, "MAIN.byFlag", ads.TransServerCycle, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}

	// The ticker pushes the symbol's value every 20ms; two samples within
	// two seconds is a generous floor (the channel drops the oldest when
	// full, so a slow consumer still sees recent samples).
	count := 0
	timeout := time.After(2 * time.Second)
loop:
	for count < 2 {
		select {
		case s := <-ch:
			if s.Handle != h {
				t.Errorf("sample handle = %d, want %d", s.Handle, h)
			}
			if len(s.Value) != 1 {
				t.Errorf("sample value = %v, want 1 byte (BOOL)", s.Value)
			}
			count++
		case <-timeout:
			break loop
		}
	}
	if count < 2 {
		t.Fatalf("cycle mode delivered %d samples in 2s, want at least 2", count)
	}

	// DEL halts the ticker; buffered samples drain, then the channel
	// closes. An in-flight tick push may race the DEL and is dropped by
	// the client (the registry entry is already gone) — either way the
	// drain ends at the close.
	if err := c.DelNotification(dst, h); err != nil {
		t.Fatalf("DelNotification: %v", err)
	}
	closed := false
	drainDeadline := time.After(2 * time.Second)
	for !closed {
		select {
		case _, ok := <-ch:
			closed = !ok
		case <-drainDeadline:
			t.Fatal("channel not closed after DEL")
		}
	}
}

func TestClientNotificationsErrors(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)
	dst := serverAddr(t)

	// Unknown symbol: resolution fails before any ADD goes out.
	if _, _, err := c.Notifications(dst, "MAIN.nope", ads.TransServerCycle, time.Millisecond); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("Notifications unknown symbol: err = %v, want ErrSymbolNotFound", err)
	}

	// Cycle time below the server's 1ms floor.
	if _, _, err := c.Notifications(dst, "MAIN.nCounter", ads.TransServerCycle, 500*time.Microsecond); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("Notifications fast cycle: err = %v, want ErrDeviceInvalidParam", err)
	}

	// Unsupported trans mode.
	if _, _, err := c.Notifications(dst, "MAIN.nCounter", 99, 0); !errors.Is(err, ads.ErrTransModeNotSupported) {
		t.Errorf("Notifications bad trans mode: err = %v, want ErrTransModeNotSupported", err)
	}

	// Close closes every live sample channel.
	_, ch, err := c.Notifications(dst, "MAIN.nCounter", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("channel still open after Close")
		}
	case <-time.After(time.Second):
		t.Fatal("channel not closed after Close")
	}
}

func TestClientConcurrentRequests(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)
	dst := serverAddr(t)

	// The client serializes requests internally (one outstanding per
	// client); hammering it from many goroutines must still round-trip
	// every request cleanly under -race.
	const goroutines = 8
	const iterations = 10
	errCh := make(chan error, goroutines*iterations)
	for i := 0; i < goroutines; i++ {
		go func() {
			for j := 0; j < iterations; j++ {
				v, err := c.ReadTyped(dst, "MAIN.nCounter")
				if err != nil {
					errCh <- err
					return
				}
				if n, ok := v.(int32); !ok || n != 42 {
					errCh <- errors.New("unexpected value")
					return
				}
			}
			errCh <- nil
		}()
	}
	// One message per worker goroutine: an error on the first bad
	// request, or a single nil after its 10 clean iterations.
	for i := 0; i < goroutines; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent request: %v", err)
		}
	}
}
