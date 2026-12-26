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
	"bytes"
	"encoding/binary"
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
	// routerNetIDStr is the Go router's identity; the client learns it from
	// the PortConnect response and addresses the server's port under it.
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

// parseNetID parses a dotted NetId, failing the test on error.
func parseNetID(t *testing.T, s string) ads.NetId {
	t.Helper()
	id, err := ads.ParseNetId(s)
	if err != nil {
		t.Fatalf("parse netid %q: %v", s, err)
	}
	return id
}

// startGoServer creates a Go server with the fixed symbol layout the tests
// assume, registers it with the router on serverPort, and starts serving.
//
// The layout mirrors server testServer (server/handler_test.go) — handle 1
// MAIN.nCounter (DINT, writable, 42), handle 2 MAIN.byFlag (BOOL, writable,
// true), handle 3 MAIN.roConst (WORD, read-only, 0x0102 LE), handle 4
// MAIN.greeting (STRING(6), writable, "hello"), handle 5 MAIN.wname
// (WSTRING(2), writable, "hi") — because handles are insertion-order and
// the tests assume them. Keep the two in sync.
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

	// Register must finish before Serve starts: both read the same conn.
	if err := s.Register(conn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go func() { _ = s.Serve(conn) }()
	return s
}

// newTestClient dials the router through client.Dial, connects to the Go
// server (the fixed netId:port every test addresses it at), and registers
// cleanup.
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

	// The client's own address: router NetId + router-allocated pool port.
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
	// The server flips CONFIG → RUN once registered with the router
	// (server.markRegistered, roadmap S1/S5), so a served server reports
	// StateRun here.
	if st.AdsState != ads.StateRun || st.DevState != 0 {
		t.Errorf("state = %+v, want {AdsState: %d, DevState: 0}", st, ads.StateRun)
	}

	// Handle resolution + raw read by handle.
	handle, err := c.GetHandle("MAIN.nCounter")
	if err != nil {
		t.Fatalf("GetHandle: %v", err)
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

	// Typed read (info fetched on first use, value decoded by data type).
	v, err := c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read = %#v, want int32(42)", v)
	}

	// Write by value (encode + write by handle), then read it back.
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

	// Write by name resolves name -> handle under the hood.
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

	// Release the handle; the server frees it and the cache forgets it.
	if err := c.ReleaseHandle(handle); err != nil {
		t.Fatalf("ReleaseHandle: %v", err)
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
	// Leave the server in its initial state for any later checks.
	if err := c.SetState(client.State{AdsState: ads.StateConfig}); err != nil {
		t.Fatalf("restore state: %v", err)
	}
}

// TestClientReadWrite exercises CmdReadWrite (0x09) end to end: the atomic
// write-then-read by handle, the raw name→handle group, and the server's
// refusal of read-only symbols.
func TestClientReadWrite(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	s := startGoServer(t, r)

	c := newTestClient(t, r)

	handle, err := c.GetHandle("MAIN.nCounter")
	if err != nil {
		t.Fatalf("GetHandle: %v", err)
	}

	// Atomic write-then-read by handle: the response carries the value as
	// it is after the write, and the server's table confirms it.
	back, err := c.ReadWriteByHandle(handle, 4, []byte{7, 0, 0, 0})
	if err != nil {
		t.Fatalf("ReadWriteByHandle: %v", err)
	}
	if len(back) != 4 || back[0] != 7 || back[1] != 0 || back[2] != 0 || back[3] != 0 {
		t.Errorf("read back = %v, want {7,0,0,0} (post-write value)", back)
	}
	sym, err := s.Table().Get("MAIN.nCounter")
	if err != nil {
		t.Fatalf("server table Get: %v", err)
	}
	if len(sym.Value) != 4 || sym.Value[0] != 7 {
		t.Errorf("server value = %v, want 7 LE", sym.Value)
	}

	// A typed read sees the same post-write value.
	v, err := c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Errorf("Read = %#v, want int32(7)", v)
	}

	// Raw form on the name→handle group (0xF003): name as write data.
	hb, err := c.ReadWrite(ads.IGrpSymHndByName, 0, 4, []byte("MAIN.byFlag"))
	if err != nil {
		t.Fatalf("ReadWrite 0xF003: %v", err)
	}
	if len(hb) != 4 || binary.LittleEndian.Uint32(hb) != 2 {
		t.Errorf("handle read back = %v, want 2", hb)
	}

	// Read-only symbols are refused with ErrAccessDenied.
	if _, err := c.ReadWriteByHandle(3, 2, []byte{1, 2}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("read/write read-only = %v, want ErrAccessDenied", err)
	}

	// An unknown handle reports ErrSymbolNotFound.
	if _, err := c.ReadWriteByHandle(99, 4, []byte{0}); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("read/write unknown handle = %v, want ErrSymbolNotFound", err)
	}
}

// TestClientStringSymbols drives STRING/WSTRING symbols end-to-end: the
// typed Read decodes the NUL-terminated PLC buffers to Go strings, the
// typed Write encodes back into the symbol's fixed buffer (exact size —
// the server enforces it), and the upload blob reports the PLC type names.
func TestClientStringSymbols(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	s := startGoServer(t, r)

	c := newTestClient(t, r)

	// Reads decode to Go strings (text up to the first NUL).
	v, err := c.Read("MAIN.greeting")
	if err != nil {
		t.Fatalf("Read STRING: %v", err)
	}
	if str, ok := v.(string); !ok || str != "hello" {
		t.Errorf("Read STRING = %#v, want \"hello\"", v)
	}
	v, err = c.Read("MAIN.wname")
	if err != nil {
		t.Fatalf("Read WSTRING: %v", err)
	}
	if str, ok := v.(string); !ok || str != "hi" {
		t.Errorf("Read WSTRING = %#v, want \"hi\"", v)
	}

	// Typed writes encode into the fixed buffer; the server table holds
	// the exact wire bytes and a re-read sees the new text.
	if err := c.Write("MAIN.greeting", "bye"); err != nil {
		t.Fatalf("Write STRING: %v", err)
	}
	sym, err := s.Table().Get("MAIN.greeting")
	if err != nil {
		t.Fatalf("table Get: %v", err)
	}
	if want := []byte("bye\x00\x00\x00\x00"); !bytes.Equal(sym.Value, want) {
		t.Errorf("server STRING value = %v, want %q", sym.Value, want)
	}
	v, err = c.Read("MAIN.greeting")
	if err != nil {
		t.Fatalf("re-read STRING: %v", err)
	}
	if str, ok := v.(string); !ok || str != "bye" {
		t.Errorf("re-read STRING = %#v, want \"bye\"", v)
	}

	if err := c.Write("MAIN.wname", "ho"); err != nil {
		t.Fatalf("Write WSTRING: %v", err)
	}
	sym, err = s.Table().Get("MAIN.wname")
	if err != nil {
		t.Fatalf("table Get: %v", err)
	}
	if want := []byte{0x68, 0x00, 0x6F, 0x00, 0x00, 0x00}; !bytes.Equal(sym.Value, want) {
		t.Errorf("server WSTRING value = %v, want %v (\"ho\" UTF-16LE + NUL)", sym.Value, want)
	}
	v, err = c.Read("MAIN.wname")
	if err != nil {
		t.Fatalf("re-read WSTRING: %v", err)
	}
	if str, ok := v.(string); !ok || str != "ho" {
		t.Errorf("re-read WSTRING = %#v, want \"ho\"", v)
	}

	// Text longer than the declared buffer is rejected before the wire.
	if err := c.Write("MAIN.greeting", "toolong!"); err == nil {
		t.Error("Write of an over-long STRING should fail")
	}

	// The upload blob carries the PLC type names and buffer sizes.
	entries, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	for _, e := range entries {
		switch e.Name {
		case "MAIN.greeting":
			if e.DataType != ads.DTString || e.Type != "STRING" || e.Size != 7 {
				t.Errorf("greeting entry = %+v, want STRING size 7", e)
			}
		case "MAIN.wname":
			if e.DataType != ads.DTWString || e.Type != "WSTRING" || e.Size != 6 {
				t.Errorf("wname entry = %+v, want WSTRING size 6", e)
			}
		}
	}
}

// TestClientBigTypeSymbols drives BIGTYPE (struct/array/user-defined)
// symbols end-to-end: the typed Read returns the raw memory image as a
// []byte, the typed Write passes []byte through with the client-side
// exact-size check, read-only symbols reject writes, and the upload blob
// reports the BIGTYPE type name and buffer sizes. It uses its own server
// fixture — the shared startGoServer layout (five symbols) is pinned by
// the ListSymbols count assertions in the other tests.
func TestClientBigTypeSymbols(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)

	s := server.NewServer(serverName, serverPort)
	tbl := s.Table()
	if _, err := tbl.Add("MAIN.pt", ads.DTBigType, []byte{1, 2, 3, 4}, true); err != nil {
		t.Fatalf("Add MAIN.pt: %v", err)
	}
	if _, err := tbl.Add("MAIN.roPt", ads.DTBigType, []byte{0xAA, 0xBB}, false); err != nil {
		t.Fatalf("Add MAIN.roPt: %v", err)
	}
	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	t.Cleanup(func() { conn.Close() })
	if err := s.Register(conn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go func() { _ = s.Serve(conn) }()

	c := newTestClient(t, r)

	// The typed Read decodes to the raw memory image.
	v, err := c.Read("MAIN.pt")
	if err != nil {
		t.Fatalf("Read BIGTYPE: %v", err)
	}
	b, ok := v.([]byte)
	if !ok {
		t.Fatalf("Read BIGTYPE = %T, want []byte", v)
	}
	if !bytes.Equal(b, []byte{1, 2, 3, 4}) {
		t.Errorf("Read BIGTYPE = %x, want 01020304", b)
	}

	// The raw read path returns the same bytes.
	data, err := c.ReadByName("MAIN.pt", 4)
	if err != nil {
		t.Fatalf("ReadByName BIGTYPE: %v", err)
	}
	if !bytes.Equal(data, []byte{1, 2, 3, 4}) {
		t.Errorf("ReadByName BIGTYPE = %x, want 01020304", data)
	}

	// The typed Write passes the image through; the server table holds
	// the exact wire bytes and a re-read sees them.
	if err := c.Write("MAIN.pt", []byte{5, 6, 7, 8}); err != nil {
		t.Fatalf("Write BIGTYPE: %v", err)
	}
	sym, err := s.Table().Get("MAIN.pt")
	if err != nil {
		t.Fatalf("table Get: %v", err)
	}
	if !bytes.Equal(sym.Value, []byte{5, 6, 7, 8}) {
		t.Errorf("server BIGTYPE value = %x, want 05060708", sym.Value)
	}
	v, err = c.Read("MAIN.pt")
	if err != nil {
		t.Fatalf("re-read BIGTYPE: %v", err)
	}
	if b, ok := v.([]byte); !ok || !bytes.Equal(b, []byte{5, 6, 7, 8}) {
		t.Errorf("re-read BIGTYPE = %#v, want [5 6 7 8]", v)
	}

	// An image whose length differs from the declared symbol size fails
	// before the wire (the client-side exact-size check).
	if err := c.Write("MAIN.pt", []byte{1, 2}); err == nil {
		t.Error("Write of a short BIGTYPE image should fail")
	}

	// Read-only BIGTYPE symbols reject writes.
	if err := c.Write("MAIN.roPt", []byte{1, 2}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("Write read-only BIGTYPE: err = %v, want ErrAccessDenied", err)
	}

	// The upload blob reports the BIGTYPE type names and buffer sizes.
	entries, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("ListSymbols = %d entries, want 2", len(entries))
	}
	for _, e := range entries {
		if e.DataType != ads.DTBigType || e.Type != "BIGTYPE" {
			t.Errorf("entry %+v, want BIGTYPE", e)
		}
	}
	if entries[0].Name != "MAIN.pt" || entries[0].Size != 4 ||
		entries[1].Name != "MAIN.roPt" || entries[1].Size != 2 {
		t.Errorf("entries = %+v, want MAIN.pt(4)/MAIN.roPt(2)", entries)
	}
}

// TestClientRawWriteByName drives the server-side 0xF004 write path
// end-to-end: the write data carries the NUL-terminated symbol name
// followed by the value bytes (a server-defined convention — no
// reference client defines this flow). The typed client never sends it
// (WriteByName resolves the handle first), so the test uses WriteRaw
// directly.
func TestClientRawWriteByName(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	// A successful write lands in the table: the typed read sees the
	// new value.
	payload := append([]byte("MAIN.nCounter\x00"), 7, 0, 0, 0)
	if err := c.WriteRaw(ads.IGrpSymValByName, 0, payload); err != nil {
		t.Fatalf("WriteRaw 0xF004: %v", err)
	}
	v, err := c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read nCounter: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Errorf("Read nCounter = %#v, want int32(7)", v)
	}

	// The table rules apply like on the handle path.
	ro := append([]byte("MAIN.roConst\x00"), 0, 0)
	if err := c.WriteRaw(ads.IGrpSymValByName, 0, ro); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("write-by-name read-only: err = %v, want ErrAccessDenied", err)
	}
	unknown := append([]byte("MAIN.nope\x00"), 1)
	if err := c.WriteRaw(ads.IGrpSymValByName, 0, unknown); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("write-by-name unknown: err = %v, want ErrSymbolNotFound", err)
	}
	short := append([]byte("MAIN.nCounter\x00"), 1, 2)
	if err := c.WriteRaw(ads.IGrpSymValByName, 0, short); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("write-by-name wrong size: err = %v, want ErrDeviceInvalidParam", err)
	}
	noNUL := []byte("MAIN.nCounter")
	if err := c.WriteRaw(ads.IGrpSymValByName, 0, noNUL); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("write-by-name missing NUL: err = %v, want ErrDeviceInvalidParam", err)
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

	// Unknown symbol -> server error in the payload Result.
	if _, err := c.GetHandle("MAIN.nope"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("GetHandle unknown: err = %v, want ErrSymbolNotFound", err)
	}
	if _, err := c.ReadByName("MAIN.nope", 4); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadByName unknown: err = %v, want ErrSymbolNotFound", err)
	}

	// Write to a read-only symbol -> ErrAccessDenied.
	if err := c.WriteByName("MAIN.roConst", []byte{0, 0}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("WriteByName read-only: err = %v, want ErrAccessDenied", err)
	}

	// Unregistered target port -> router error in the header ErrorCode.
	// Re-Connecting to the dead port retargets the client for this check.
	if err := c.Connect(routerNetIDStr, 9999); err != nil {
		t.Fatalf("Connect to unregistered port: %v", err)
	}
	if _, err := c.ReadByHandle(1, 4); !errors.Is(err, ads.ErrPortNotRegistered) {
		t.Errorf("read unregistered port: err = %v, want ErrPortNotRegistered", err)
	}
}

// TestClientPortFromPortConnect replaces the old ClosePort/OpenPort
// reopen test: the port is now opened once, by the PortConnect handshake
// during Dial. The handshake yields the router's NetId and a pool port,
// and reads work against the bound target.
func TestClientPortFromPortConnect(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	// The PortConnect response carries the router's NetId and the
	// router-allocated port (lowest free in the client pool).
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

func TestClientNotificationsOnCha(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	start := time.Now()
	h, ch, err := c.Notifications("MAIN.nCounter", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	if h == 0 {
		t.Fatal("Notifications returned handle 0")
	}

	// A write that changes the value pushes one sample.
	if err := c.Write("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write: %v", err)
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
	if err := c.Write("MAIN.nCounter", int32(7)); err != nil {
		t.Fatalf("Write same: %v", err)
	}
	select {
	case s := <-ch:
		t.Fatalf("unexpected sample on unchanged write: %+v", s)
	case <-time.After(300 * time.Millisecond):
	}

	// A different value pushes again.
	if err := c.Write("MAIN.nCounter", int32(8)); err != nil {
		t.Fatalf("Write 8: %v", err)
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
	if err := c.DelNotification(h); err != nil {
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

// TestClientStringNotifications drives STRING/WSTRING symbols through
// device notifications: a push carries the symbol's whole NUL-terminated
// buffer, and ads.DecodeValue turns it back into the Go string. Before this
// test the notification path had only been exercised with DINT/BOOL
// symbols; strings are the variable-size type class, so the sample-size
// rules (CbSample = the symbol's wire size) get their end-to-end check
// here.
func TestClientStringNotifications(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	// STRING(6): the wire buffer is 7 bytes (text + NUL + zero padding).
	h, ch, err := c.Notifications("MAIN.greeting", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("Notifications STRING: %v", err)
	}
	if err := c.Write("MAIN.greeting", "world"); err != nil {
		t.Fatalf("Write STRING: %v", err)
	}
	select {
	case s := <-ch:
		if s.Handle != h {
			t.Errorf("sample handle = %d, want %d", s.Handle, h)
		}
		if len(s.Value) != 7 {
			t.Fatalf("sample value = % X, want the whole 7-byte STRING buffer", s.Value)
		}
		v, derr := ads.DecodeValue(ads.DTString, s.Value)
		if derr != nil {
			t.Fatalf("decode STRING sample: %v", derr)
		}
		if v != "world" {
			t.Errorf("decoded STRING sample = %q, want %q", v, "world")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ONCHA sample after STRING write")
	}

	// Rewriting the same text changes nothing: no push (the ONCHA compare
	// covers the whole buffer, padding included).
	if err := c.Write("MAIN.greeting", "world"); err != nil {
		t.Fatalf("Write same STRING: %v", err)
	}
	select {
	case s := <-ch:
		t.Fatalf("unexpected sample on unchanged STRING write: %+v", s)
	case <-time.After(300 * time.Millisecond):
	}

	if err := c.DelNotification(h); err != nil {
		t.Fatalf("DelNotification STRING: %v", err)
	}

	// WSTRING(2): the wire buffer is 6 bytes (UTF-16LE + NUL word + padding).
	wh, wch, err := c.Notifications("MAIN.wname", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("Notifications WSTRING: %v", err)
	}
	if err := c.Write("MAIN.wname", "ho"); err != nil {
		t.Fatalf("Write WSTRING: %v", err)
	}
	select {
	case s := <-wch:
		if s.Handle != wh {
			t.Errorf("sample handle = %d, want %d", s.Handle, wh)
		}
		if len(s.Value) != 6 {
			t.Fatalf("sample value = % X, want the whole 6-byte WSTRING buffer", s.Value)
		}
		v, derr := ads.DecodeValue(ads.DTWString, s.Value)
		if derr != nil {
			t.Fatalf("decode WSTRING sample: %v", derr)
		}
		if v != "ho" {
			t.Errorf("decoded WSTRING sample = %q, want %q", v, "ho")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ONCHA sample after WSTRING write")
	}
	if err := c.DelNotification(wh); err != nil {
		t.Fatalf("DelNotification WSTRING: %v", err)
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

	h, ch, err := c.Notifications("MAIN.byFlag", ads.TransServerCycle, 20*time.Millisecond)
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
	if err := c.DelNotification(h); err != nil {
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

	// Unknown symbol: resolution fails before any ADD goes out.
	if _, _, err := c.Notifications("MAIN.nope", ads.TransServerCycle, time.Millisecond); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("Notifications unknown symbol: err = %v, want ErrSymbolNotFound", err)
	}

	// Cycle time below the server's 1ms floor.
	if _, _, err := c.Notifications("MAIN.nCounter", ads.TransServerCycle, 500*time.Microsecond); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("Notifications fast cycle: err = %v, want ErrDeviceInvalidParam", err)
	}

	// Unsupported trans mode.
	if _, _, err := c.Notifications("MAIN.nCounter", 99, 0); !errors.Is(err, ads.ErrTransModeNotSupported) {
		t.Errorf("Notifications bad trans mode: err = %v, want ErrTransModeNotSupported", err)
	}

	// Close closes every live sample channel.
	_, ch, err := c.Notifications("MAIN.nCounter", ads.TransServerOnCha, 0)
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

	// The client serializes requests internally (one outstanding per
	// client); hammering it from many goroutines must still round-trip
	// every request cleanly under -race.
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
	// One message per worker goroutine: an error on the first bad
	// request, or a single nil after its 10 clean iterations.
	for i := 0; i < goroutines; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent request: %v", err)
		}
	}
}

// --- write-control data buffer ----------------------------------------------

func TestClientSetStateWithData(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)
	c := newTestClient(t, r)

	// The write-control data buffer (AdsSyncWriteControlReqEx) rides
	// along after the 8-byte header; the server accepts it and stores
	// only the state pair.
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

// --- client-side symbol download ---------------------------------------------

func TestClientDownloadSymbols(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)
	c := newTestClient(t, r)

	// A new symbol: registered zero-initialized at its declared size,
	// visible through SymbolInfo and ListSymbols, reads as its zero value.
	fresh := []ads.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 100, Size: 4, DataType: ads.DTDInt, Name: "MAIN.dlNew", Type: "DINT"},
	}
	if err := c.DownloadSymbols(fresh); err != nil {
		t.Fatalf("DownloadSymbols: %v", err)
	}
	info, err := c.SymbolInfo("MAIN.dlNew")
	if err != nil {
		t.Fatalf("SymbolInfo after download: %v", err)
	}
	if info.Name != "MAIN.dlNew" || info.DataType != ads.DTDInt || info.Size != 4 {
		t.Errorf("info after download = %+v", info)
	}
	v, err := c.Read("MAIN.dlNew")
	if err != nil {
		t.Fatalf("Read after download: %v", err)
	}
	if v != int32(0) {
		t.Errorf("value = %v, want int32(0)", v)
	}
	syms, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	found := false
	for _, s := range syms {
		if s.Name == "MAIN.dlNew" {
			found = true
		}
	}
	if !found {
		t.Error("MAIN.dlNew missing from ListSymbols after download")
	}

	// A read-only download refuses writes (SymFlagReadOnly).
	ro := []ads.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 101, Size: 4, DataType: ads.DTDInt, Name: "MAIN.dlRO", Type: "DINT", Flags: ads.SymFlagReadOnly},
	}
	if err := c.DownloadSymbols(ro); err != nil {
		t.Fatalf("DownloadSymbols(read-only): %v", err)
	}
	if err := c.Write("MAIN.dlRO", int32(7)); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("write to read-only download = %v, want ErrAccessDenied", err)
	}

	// An existing symbol keeps its value when re-downloaded at the same
	// size (in-place update; the handle and the stored value survive).
	if err := c.Write("MAIN.nCounter", int32(99)); err != nil {
		t.Fatalf("Write MAIN.nCounter: %v", err)
	}
	again := []ads.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 1, Size: 4, DataType: ads.DTDInt, Name: "MAIN.nCounter", Type: "DINT"},
	}
	if err := c.DownloadSymbols(again); err != nil {
		t.Fatalf("re-download: %v", err)
	}
	v, err = c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read after re-download: %v", err)
	}
	if v != int32(99) {
		t.Errorf("value after re-download = %v, want int32(99)", v)
	}

	// A definition the server rejects (size disagrees with the type)
	// fails the whole download with ErrDeviceInvalidParam.
	bad := []ads.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 102, Size: 3, DataType: ads.DTDInt, Name: "MAIN.dlBad", Type: "DINT"},
	}
	if err := c.DownloadSymbols(bad); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("DownloadSymbols(size mismatch) = %v, want ErrDeviceInvalidParam", err)
	}
}

// TestClientHandlerHooks proves the server's handler override hooks
// (server.Server's OnRead/OnWrite, set before Serve) end to end: a
// non-nil hook fully takes over the command, so the hooks serve a custom
// index group the server does not know and delegate handle-based symbol
// access to the built-in table — the full client → router → server →
// response loop.
//
// Name-based access (c.Read/c.Write by name) cannot work through a hooked
// server: resolving a name is a CmdRead on 0xF003 whose payload carries
// the symbol name after the request header, and the hooks do not see those
// tail bytes (the limitation server.go documents). The test therefore
// drives the handle-based groups, which the hooks serve through the
// Table() escape hatch.
func TestClientHandlerHooks(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)

	s := server.NewServer(serverName, serverPort)
	if err := s.AddSymbol("MAIN.nCounter", ads.DTDInt, []byte{42, 0, 0, 0}); err != nil {
		t.Fatalf("Add nCounter: %v", err)
	}

	// The hooks run on the serving goroutine; the captured state is
	// guarded so the test can inspect it after a round-trip returned.
	var (
		hookMu   sync.Mutex
		gotWrite []byte
	)
	s.OnRead = func(indexGroup, indexOffset uint, length int) ([]byte, error) {
		switch {
		case indexGroup == 0xFFFF: // a group the server does not know
			return []byte{0xCA, 0xFE}, nil
		case indexGroup == uint(ads.IGrpSymValByHnd):
			// The escape hatch: serve the built-in group from the table.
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

	// Custom group: served by the hooks, not the symbol table.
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

	// Built-in handle-based group: the hook serves it from the table
	// through the escape hatch. The handle comes from the server's own
	// table — a hooked server cannot resolve names (see the test doc).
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
