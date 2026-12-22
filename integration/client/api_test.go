// Full public-API matrix (roadmap M4): every client method over real TCP
// through the Go router to the Go server, with the server's own symbol
// table and device state verifying the writes — the client sees the wire,
// the table sees the truth. Complements client_test.go (round-trip, error
// propagation, port reopen, concurrency).
package integration

import (
	"bytes"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

func TestClientFullAPIMatrix(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	dst := serverAddr(t)

	// Both dial entry points reach the router (NewClient is covered in
	// client/api_test.go, which needs the conventional 127.0.0.1:48898).
	c, err := client.DialTimeout(r.Address(), 5*time.Second)
	if err != nil {
		t.Fatalf("DialTimeout: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	// Device info.
	info, err := c.ReadDeviceInfo(dst)
	if err != nil {
		t.Fatalf("ReadDeviceInfo: %v", err)
	}
	if info.Name != serverName {
		t.Errorf("device name = %q, want %q", info.Name, serverName)
	}

	// State: the served server reports RUN, SetState moves it, and the
	// server's own state confirms (not just the client's echo).
	st, err := c.GetState(dst)
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	if st.AdsState != ads.StateRun {
		t.Errorf("state = %+v, want AdsState %d", st, ads.StateRun)
	}
	if err := c.SetState(dst, ads.StateStop, 0); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if got := s.State(); got.AdsState != ads.StateStop {
		t.Errorf("server state = %+v, want AdsState %d", got, ads.StateStop)
	}
	if err := c.SetState(dst, ads.StateRun, 0); err != nil {
		t.Fatalf("restore state: %v", err)
	}

	// Handles follow insertion order (startGoServer's layout).
	h1, err := c.GetHandle(dst, "MAIN.nCounter")
	if err != nil || h1 != 1 {
		t.Fatalf("GetHandle MAIN.nCounter = %d, %v; want 1", h1, err)
	}
	h2, err := c.GetHandle(dst, "MAIN.byFlag")
	if err != nil || h2 != 2 {
		t.Fatalf("GetHandle MAIN.byFlag = %d, %v; want 2", h2, err)
	}
	h3, err := c.GetHandle(dst, "MAIN.roConst")
	if err != nil || h3 != 3 {
		t.Fatalf("GetHandle MAIN.roConst = %d, %v; want 3", h3, err)
	}

	// Raw write by handle, verified against the server's table.
	if err := c.WriteByHandle(dst, h1, []byte{7, 0, 0, 0}); err != nil {
		t.Fatalf("WriteByHandle: %v", err)
	}
	if v := s.Symbols()["MAIN.nCounter"].Value; !bytes.Equal(v, []byte{7, 0, 0, 0}) {
		t.Errorf("table MAIN.nCounter = %v, want 7 LE", v)
	}

	// Raw read (arbitrary group) and read by handle return the new value.
	data, err := c.Read(dst, ads.IGrpSymValByHnd, h1, 4)
	if err != nil || !bytes.Equal(data, []byte{7, 0, 0, 0}) {
		t.Fatalf("Read = %v, %v; want 7 LE", data, err)
	}
	data, err = c.ReadByHandle(dst, h1, 4)
	if err != nil || !bytes.Equal(data, []byte{7, 0, 0, 0}) {
		t.Fatalf("ReadByHandle = %v, %v; want 7 LE", data, err)
	}

	// Raw write again, then typed reads of every symbol type in the table.
	if err := c.Write(dst, ads.IGrpSymValByHnd, h1, []byte{9, 0, 0, 0}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	v, err := c.ReadTyped(dst, "MAIN.nCounter")
	if err != nil {
		t.Fatalf("ReadTyped nCounter: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 9 {
		t.Errorf("ReadTyped nCounter = %#v, want int32(9)", v)
	}
	v, err = c.ReadTyped(dst, "MAIN.byFlag")
	if err != nil {
		t.Fatalf("ReadTyped byFlag: %v", err)
	}
	if b, ok := v.(bool); !ok || !b {
		t.Errorf("ReadTyped byFlag = %#v, want true", v)
	}
	v, err = c.ReadTyped(dst, "MAIN.roConst")
	if err != nil {
		t.Fatalf("ReadTyped roConst: %v", err)
	}
	if w, ok := v.(uint16); !ok || w != 0x0102 {
		t.Errorf("ReadTyped roConst = %#v, want uint16(0x0102)", v)
	}

	// Write by name and by value, both verified against the table.
	if err := c.WriteByName(dst, "MAIN.byFlag", []byte{0}); err != nil {
		t.Fatalf("WriteByName: %v", err)
	}
	if v := s.Symbols()["MAIN.byFlag"].Value; len(v) != 1 || v[0] != 0 {
		t.Errorf("table MAIN.byFlag = %v, want false", v)
	}
	if err := c.WriteValue(dst, "MAIN.nCounter", int32(11)); err != nil {
		t.Fatalf("WriteValue: %v", err)
	}
	if v := s.Symbols()["MAIN.nCounter"].Value; !bytes.Equal(v, []byte{11, 0, 0, 0}) {
		t.Errorf("table MAIN.nCounter = %v, want 11 LE", v)
	}

	// Read-only symbol: both write paths are denied and the table keeps
	// its original value.
	if err := c.WriteByHandle(dst, h3, []byte{1, 0}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("WriteByHandle read-only = %v, want ErrAccessDenied", err)
	}
	if err := c.WriteValue(dst, "MAIN.roConst", uint16(1)); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("WriteValue read-only = %v, want ErrAccessDenied", err)
	}
	if v := s.Symbols()["MAIN.roConst"].Value; !bytes.Equal(v, []byte{0x02, 0x01}) {
		t.Errorf("table MAIN.roConst = %v, want 0x0102 LE (unchanged)", v)
	}

	// Symbol info matches the table for every symbol.
	for name, want := range map[string]struct {
		handle uint32
		size   uint32
		dtype  uint32
	}{
		"MAIN.nCounter": {1, 4, ads.DTDInt},
		"MAIN.byFlag":   {2, 1, ads.DTBool},
		"MAIN.roConst":  {3, 2, ads.DTWord},
	} {
		e, err := c.SymbolInfo(dst, name)
		if err != nil {
			t.Fatalf("SymbolInfo %s: %v", name, err)
		}
		if e.IOffset != want.handle || e.Size != want.size || e.DataType != want.dtype {
			t.Errorf("SymbolInfo %s = %+v, want handle %d size %d type %#x",
				name, e, want.handle, want.size, want.dtype)
		}
	}

	// The listing matches the table: same names, same handles.
	entries, err := c.ListSymbols(dst)
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("ListSymbols = %d entries, want 3", len(entries))
	}
	table := s.Symbols()
	for _, e := range entries {
		sym, ok := table[e.Name]
		if !ok {
			t.Errorf("listed symbol %q missing from the server table", e.Name)
			continue
		}
		if sym.Handle != e.IOffset || sym.DataType != e.DataType || uint32(len(sym.Value)) != e.Size {
			t.Errorf("entry %s = %+v, table = %+v", e.Name, e, sym)
		}
	}

	// Unknown symbol: every name-keyed path reports ErrSymbolNotFound.
	if _, err := c.GetHandle(dst, "MAIN.nope"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("GetHandle unknown = %v, want ErrSymbolNotFound", err)
	}
	if _, err := c.ReadByName(dst, "MAIN.nope", 4); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadByName unknown = %v, want ErrSymbolNotFound", err)
	}
	if err := c.WriteByName(dst, "MAIN.nope", []byte{1}); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("WriteByName unknown = %v, want ErrSymbolNotFound", err)
	}

	// Release, then re-resolve: handles are reusable after release.
	if err := c.ReleaseHandle(dst, h1); err != nil {
		t.Fatalf("ReleaseHandle: %v", err)
	}
	if h, err := c.GetHandle(dst, "MAIN.nCounter"); err != nil || h != 1 {
		t.Errorf("GetHandle after release = %d, %v; want 1", h, err)
	}

	// A closed client fails every operation.
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := c.GetState(dst); !errors.Is(err, client.ErrClosed) {
		t.Errorf("GetState after Close = %v, want client.ErrClosed", err)
	}
	if _, err := c.ReadTyped(dst, "MAIN.nCounter"); !errors.Is(err, client.ErrClosed) {
		t.Errorf("ReadTyped after Close = %v, want client.ErrClosed", err)
	}
}

func TestClientDialVariants(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)

	// Dial and DialTimeout both work against the running router; the
	// server is not needed for the dial itself.
	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	_ = c.Close()

	c2, err := client.DialTimeout(r.Address(), 2*time.Second)
	if err != nil {
		t.Fatalf("DialTimeout: %v", err)
	}
	_ = c2.Close()

	// Connection refused.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	dead := ln.Addr().String()
	_ = ln.Close()
	if _, err := client.Dial(dead); err == nil {
		t.Fatal("Dial to a closed port should fail")
	}
}
