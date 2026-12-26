// End-to-end tests: Go client → Go router → Go
// server, all in one process over real TCP.
package integration

import (
	"bytes"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

const (
	// routerNetIDStr is the router's AMS identity.
	// The client learns it from PortConnect.
	routerNetIDStr = "192.168.100.10.1.1"

	// serverPort is the server's AMS port (non-pool).
	serverPort = 851

	serverName = "TESTSERVER"
)

// startRouter runs a Go router in-process.
// Binds synchronously on an ephemeral port.
func startRouter(t *testing.T, netID ads.NetId) *router.Router {
	t.Helper()

	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })
	return r
}

// parseNetID parses a dotted NetId or fails.
func parseNetID(t *testing.T, s string) ads.NetId {
	t.Helper()
	id, err := ads.ParseNetId(s)
	if err != nil {
		t.Fatalf("parse netid %q: %v", s, err)
	}
	return id
}

// startGoServer serves the fixed test symbol layout
// on serverPort; keep it in sync with server tests.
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
	add("MAIN.greeting", ads.DTString, []byte("hello\x00\x00"), true)
	add("MAIN.wname", ads.DTWString, []byte{0x68, 0x00, 0x69, 0x00, 0x00, 0x00}, true)

	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	t.Cleanup(func() { conn.Close() })

	// Register before Serve: both read the same conn.
	if err := s.Register(conn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go func() { _ = s.Serve(conn) }()
	return s
}

// newTestClient dials the router and connects.
// To the fixed netId:port, with cleanup.
func newTestClient(t *testing.T, r *router.Router) *client.Client {
	t.Helper()

	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("client dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(routerNetIDStr, serverPort); err != nil {
		t.Fatalf("client connect: %v", err)
	}
	return c
}

func TestClientRoundTrip(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	// Client address: router NetId + pool port.
	addr := c.LocalAddr()
	if addr.NetId != netID {
		t.Errorf("client netId = %v, want router's %v", addr.NetId, netID)
	}
	if addr.Port < ads.PortBase || addr.Port >= ads.PortBase+ads.NumPortsMax {
		t.Errorf("client port = %d, want within pool [%d, %d)", addr.Port, ads.PortBase, ads.PortBase+ads.NumPortsMax)
	}

	// Device info and state.
	info, err := c.ReadDeviceInfo()
	if err != nil {
		t.Fatalf("ReadDeviceInfo: %v", err)
	}
	if info.Name != serverName {
		t.Errorf("device name = %q, want %q", info.Name, serverName)
	}
	st, err := c.GetState()
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	// A registered server reports StateRun
	// (registration flips CONFIG → RUN).
	if st.AdsState != ads.StateRun || st.DevState != 0 {
		t.Errorf("state = %+v, want {AdsState: %d, DevState: 0}", st, ads.StateRun)
	}

	// Handle resolution + raw read by handle.
	handle, err := c.CreateVariableHandle("MAIN.nCounter")
	if err != nil {
		t.Fatalf("CreateVariableHandle: %v", err)
	}
	if handle != 1 {
		t.Errorf("handle = %d, want 1 (insertion order)", handle)
	}
	data, err := c.ReadByHandle(handle, 4)
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	if len(data) != 4 || data[0] != 42 {
		t.Errorf("read data = %v, want 42 LE", data)
	}

	// Read by name.
	data, err = c.ReadByName("MAIN.byFlag", 1)
	if err != nil {
		t.Fatalf("ReadByName: %v", err)
	}
	if len(data) != 1 || data[0] != 1 {
		t.Errorf("byFlag = %v, want true", data)
	}

	// Typed read: info fetched, value decoded.
	v, err := c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read = %#v, want int32(42)", v)
	}

	// Write by value, then read it back.
	if err := c.Write("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	v, err = c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read after write: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Errorf("Read after write = %#v, want int32(7)", v)
	}

	// Write by name resolves the handle first.
	if err := c.WriteByName("MAIN.byFlag", []byte{0}); err != nil {
		t.Fatalf("WriteByName: %v", err)
	}
	data, err = c.ReadByName("MAIN.byFlag", 1)
	if err != nil {
		t.Fatalf("ReadByName after write: %v", err)
	}
	if data[0] != 0 {
		t.Errorf("byFlag = %v, want false", data)
	}

	// Symbol listing and single-symbol info.
	entries, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if len(entries) != 5 {
		t.Errorf("ListSymbols returned %d entries, want 5", len(entries))
	}
	entry, err := c.SymbolInfo("MAIN.roConst")
	if err != nil {
		t.Fatalf("SymbolInfo: %v", err)
	}
	if entry.DataType != ads.DTWord || entry.Size != 2 {
		t.Errorf("roConst info = {type: %#x, size: %d}, want {DTWord, 2}", entry.DataType, entry.Size)
	}

	// Release the handle; server and cache forget it.
	if err := c.DeleteVariableHandle(handle); err != nil {
		t.Fatalf("DeleteVariableHandle: %v", err)
	}

	// State change round-trips.
	if err := c.SetState(client.State{AdsState: ads.StateRun}); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	st, err = c.GetState()
	if err != nil {
		t.Fatalf("GetState after SetState: %v", err)
	}
	if st.AdsState != ads.StateRun {
		t.Errorf("state after SetState = %+v, want AdsState %d", st, ads.StateRun)
	}
	// Leave the server in its initial state.
	if err := c.SetState(client.State{AdsState: ads.StateConfig}); err != nil {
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

	// Unknown symbol: server error in the payload.
	if _, err := c.CreateVariableHandle("MAIN.nope"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("CreateVariableHandle unknown: err = %v, want ErrSymbolNotFound", err)
	}
	if _, err := c.ReadByName("MAIN.nope", 4); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadByName unknown: err = %v, want ErrSymbolNotFound", err)
	}

	// Write to a read-only symbol -> ErrAccessDenied.
	if err := c.WriteByName("MAIN.roConst", []byte{0, 0}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("WriteByName read-only: err = %v, want ErrAccessDenied", err)
	}

	// Unregistered port: router error ErrorCode.
	// Connect to the dead port retargets the client.
	if err := c.Connect(routerNetIDStr, 9999); err != nil {
		t.Fatalf("Connect to unregistered port: %v", err)
	}
	if _, err := c.ReadByHandle(1, 4); !errors.Is(err, ads.ErrPortNotRegistered) {
		t.Errorf("read unregistered port: err = %v, want ErrPortNotRegistered", err)
	}
}

// TestClientPortFromPortConnect covers PortConnect.
// Dial binds NetId + pool port once.
func TestClientPortFromPortConnect(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	// PortConnect yields router NetId + pool port.
	addr := c.LocalAddr()
	if addr.NetId != netID {
		t.Errorf("LocalAddr netId = %v, want %v", addr.NetId, netID)
	}
	if addr.Port < ads.PortBase || addr.Port >= ads.PortBase+ads.NumPortsMax {
		t.Errorf("port = %d, want a pool port (%d..%d)",
			addr.Port, ads.PortBase, ads.PortBase+ads.NumPortsMax-1)
	}

	data, err := c.ReadByName("MAIN.nCounter", 4)
	if err != nil {
		t.Fatalf("ReadByName: %v", err)
	}
	if data[0] != 42 {
		t.Errorf("read = %v, want 42", data)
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

	// The client serializes requests internally;
	// concurrent callers must still round-trip.
	const goroutines = 8
	const iterations = 10
	errCh := make(chan error, goroutines*iterations)
	for i := 0; i < goroutines; i++ {
		go func() {
			for j := 0; j < iterations; j++ {
				v, err := c.Read("MAIN.nCounter")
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
	// One message per worker: first error or nil.
	for i := 0; i < goroutines; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent request: %v", err)
		}
	}
}

// --- write-control data buffer ---

func TestClientSetStateWithData(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)
	c := newTestClient(t, r)

	// SetState data rides after the 8-byte header;
	// the server stores only the state pair.
	ctrl := []byte{0xDE, 0xAD, 0xBE, 0xEF}
	if err := c.SetState(client.State{AdsState: ads.StateInit}, ctrl...); err != nil {
		t.Fatalf("SetState with data: %v", err)
	}
	st, err := c.GetState()
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	if st.AdsState != ads.StateInit {
		t.Errorf("AdsState = %d, want StateInit (%d)", st.AdsState, ads.StateInit)
	}
}

// --- client-side symbol download ---

// TestClientHandlerHooks: OnRead/OnWrite hooks
// take over commands; table serves handles.
func TestClientHandlerHooks(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)

	s := server.NewServer(serverName, serverPort)
	if err := s.AddSymbol("MAIN.nCounter", ads.DTDInt, []byte{42, 0, 0, 0}); err != nil {
		t.Fatalf("Add nCounter: %v", err)
	}

	// Hooks run on the serving goroutine;
	// captured state is mutex-guarded.
	var (
		hookMu   sync.Mutex
		gotWrite []byte
	)
	s.OnRead = func(indexGroup, indexOffset uint, length int) ([]byte, error) {
		switch {
		case indexGroup == 0xFFFF: // a group the server does not know
			return []byte{0xCA, 0xFE}, nil
		case indexGroup == uint(ads.IGrpSymValByHnd):
			// Escape hatch: serve the built-in group.
			sym, err := s.Table().GetByHandle(uint32(indexOffset))
			if err != nil {
				return nil, err
			}
			return sym.Value, nil
		}
		return nil, errors.New("hook: unsupported index group")
	}
	s.OnWrite = func(indexGroup, indexOffset uint, data []byte) error {
		switch {
		case indexGroup == 0xFFFF:
			hookMu.Lock()
			gotWrite = data
			hookMu.Unlock()
			return nil
		case indexGroup == uint(ads.IGrpSymValByHnd):
			sym, err := s.Table().GetByHandle(uint32(indexOffset))
			if err != nil {
				return err
			}
			_, err = s.Table().SetWithOld(sym.Name, data)
			return err
		}
		return errors.New("hook: unsupported index group")
	}

	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := s.Register(conn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go func() { _ = s.Serve(conn) }()

	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("client dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(routerNetIDStr, serverPort); err != nil {
		t.Fatalf("client connect: %v", err)
	}

	// Custom group: served by the hooks.
	data, err := c.ReadRaw(0xFFFF, 0, 2)
	if err != nil {
		t.Fatalf("ReadRaw custom group: %v", err)
	}
	if !bytes.Equal(data, []byte{0xCA, 0xFE}) {
		t.Errorf("custom-group read = %v, want CAFE", data)
	}
	if err := c.WriteRaw(0xFFFF, 0, []byte{1, 2, 3}); err != nil {
		t.Fatalf("WriteRaw custom group: %v", err)
	}
	hookMu.Lock()
	sent := append([]byte(nil), gotWrite...)
	hookMu.Unlock()
	if !bytes.Equal(sent, []byte{1, 2, 3}) {
		t.Errorf("hook write data = %v, want 010203", sent)
	}

	// Built-in handle group: served from the table.
	// A hooked server cannot resolve names.
	sym, err := s.Table().Get("MAIN.nCounter")
	if err != nil {
		t.Fatalf("table get nCounter: %v", err)
	}
	data, err = c.ReadByHandle(sym.Handle, 4)
	if err != nil {
		t.Fatalf("ReadByHandle nCounter: %v", err)
	}
	if !bytes.Equal(data, []byte{42, 0, 0, 0}) {
		t.Errorf("nCounter = %v, want 42", data)
	}
	if err := c.WriteByHandle(sym.Handle, []byte{7, 0, 0, 0}); err != nil {
		t.Fatalf("WriteByHandle nCounter: %v", err)
	}
	data, err = c.ReadByHandle(sym.Handle, 4)
	if err != nil {
		t.Fatalf("ReadByHandle nCounter after write: %v", err)
	}
	if !bytes.Equal(data, []byte{7, 0, 0, 0}) {
		t.Errorf("nCounter after write = %v, want 7", data)
	}
}
