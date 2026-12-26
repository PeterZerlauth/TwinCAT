// End-to-end tests: Go client → Go router → Go
// server, all in one process over real TCP.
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

// TestClientReadWrite exercises CmdReadWrite.
// Atomic IO, raw 0xF003, read-only refusal.
func TestClientReadWrite(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	s := startGoServer(t, r)

	c := newTestClient(t, r)

	handle, err := c.CreateVariableHandle("MAIN.nCounter")
	if err != nil {
		t.Fatalf("CreateVariableHandle: %v", err)
	}

	// Atomic write-then-read returns the new value.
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

	// Raw 0xF003 form: the name is the write data.
	hb, err := c.ReadWrite(ads.IGrpSymHndByName, 0, 4, []byte("MAIN.byFlag"))
	if err != nil {
		t.Fatalf("ReadWrite 0xF003: %v", err)
	}
	if len(hb) != 4 || binary.LittleEndian.Uint32(hb) != 2 {
		t.Errorf("handle read back = %v, want 2", hb)
	}

	// Read-only symbols are refused (ErrAccessDenied).
	if _, err := c.ReadWriteByHandle(3, 2, []byte{1, 2}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("read/write read-only = %v, want ErrAccessDenied", err)
	}

	// An unknown handle reports ErrSymbolNotFound.
	if _, err := c.ReadWriteByHandle(99, 4, []byte{0}); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("read/write unknown handle = %v, want ErrSymbolNotFound", err)
	}
}

// TestClientStringSymbols covers STRING/WSTRING.
// Typed decode/encode and upload type names.
func TestClientStringSymbols(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	s := startGoServer(t, r)

	c := newTestClient(t, r)

	// Reads decode to Go strings (up to first NUL).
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

	// Typed writes encode into the fixed buffer;
	// the table holds the exact wire bytes.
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

	// Over-long text is rejected before the wire.
	if err := c.Write("MAIN.greeting", "toolong!"); err == nil {
		t.Error("Write of an over-long STRING should fail")
	}

	// The upload blob carries PLC type names.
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

// TestClientBigTypeSymbols covers BIGTYPE IO.
// With its own server fixture (2 symbols).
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

	// Typed Write passes the image through;
	// the table holds the exact wire bytes.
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

	// A wrong-length image fails before the wire.
	if err := c.Write("MAIN.pt", []byte{1, 2}); err == nil {
		t.Error("Write of a short BIGTYPE image should fail")
	}

	// Read-only BIGTYPE symbols reject writes.
	if err := c.Write("MAIN.roPt", []byte{1, 2}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("Write read-only BIGTYPE: err = %v, want ErrAccessDenied", err)
	}

	// The upload blob reports BIGTYPE type names.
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

// TestClientRawWriteByName: 0xF004 raw write.
// Data is NUL-terminated name + value bytes.
func TestClientRawWriteByName(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	// A successful write lands in the table.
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

	// Rewriting the same value pushes nothing.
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

	// DEL closes the channel; no samples in flight.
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

// TestClientStringNotifications: string pushes.
// They carry whole NUL-terminated buffers.
func TestClientStringNotifications(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)

	c := newTestClient(t, r)

	// STRING(6) buffer: 7 bytes (text + NUL + pad).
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

	// An unchanged write pushes nothing;
	// ONCHA compares the whole buffer.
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

	// WSTRING(2) buffer: 6 bytes (UTF-16LE + NUL).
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

	// The 20ms ticker should push at least twice.
	// The channel drops the oldest when full.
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

	// DEL stops the ticker and closes the channel.
	// In-flight ticks may race the DEL and drop.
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

	// Unknown symbol: resolution fails before ADD.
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

func TestClientDownloadSymbols(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	startGoServer(t, r)
	c := newTestClient(t, r)

	// A new symbol registers zero-initialized;
	// reading it back yields the zero value.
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

	// A read-only download refuses writes.
	ro := []ads.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 101, Size: 4, DataType: ads.DTDInt, Name: "MAIN.dlRO", Type: "DINT", Flags: ads.SymFlagReadOnly},
	}
	if err := c.DownloadSymbols(ro); err != nil {
		t.Fatalf("DownloadSymbols(read-only): %v", err)
	}
	if err := c.Write("MAIN.dlRO", int32(7)); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("write to read-only download = %v, want ErrAccessDenied", err)
	}

	// Re-download at the same size keeps the value.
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

	// A bad definition fails the whole download.
	bad := []ads.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 102, Size: 3, DataType: ads.DTDInt, Name: "MAIN.dlBad", Type: "DINT"},
	}
	if err := c.DownloadSymbols(bad); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("DownloadSymbols(size mismatch) = %v, want ErrDeviceInvalidParam", err)
	}
}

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
