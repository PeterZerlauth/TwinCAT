// Full public-API matrix over real TCP.
// Writes verified against the symbol table.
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

	// Both dial entry points reach the router.
	c, err := client.DialTimeout(r.Address(), 5*time.Second)
	if err != nil {
		t.Fatalf("DialTimeout: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(routerNetIDStr, serverPort); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Device info.
	info, err := c.ReadDeviceInfo()
	if err != nil {
		t.Fatalf("ReadDeviceInfo: %v", err)
	}
	if info.Name != serverName {
		t.Errorf("device name = %q, want %q", info.Name, serverName)
	}

	// State changes are confirmed server-side.
	st, err := c.GetState()
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	if st.AdsState != ads.StateRun {
		t.Errorf("state = %+v, want AdsState %d", st, ads.StateRun)
	}
	if err := c.SetState(client.State{AdsState: ads.StateStop}); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if got := s.State(); got.AdsState != ads.StateStop {
		t.Errorf("server state = %+v, want AdsState %d", got, ads.StateStop)
	}
	if err := c.SetState(client.State{AdsState: ads.StateRun}); err != nil {
		t.Fatalf("restore state: %v", err)
	}

	// Handles follow insertion order.
	h1, err := c.CreateVariableHandle("MAIN.nCounter")
	if err != nil || h1 != 1 {
		t.Fatalf("CreateVariableHandle MAIN.nCounter = %d, %v; want 1", h1, err)
	}
	h2, err := c.CreateVariableHandle("MAIN.byFlag")
	if err != nil || h2 != 2 {
		t.Fatalf("CreateVariableHandle MAIN.byFlag = %d, %v; want 2", h2, err)
	}
	h3, err := c.CreateVariableHandle("MAIN.roConst")
	if err != nil || h3 != 3 {
		t.Fatalf("CreateVariableHandle MAIN.roConst = %d, %v; want 3", h3, err)
	}

	// Raw write by handle, checked against the table.
	if err := c.WriteByHandle(h1, []byte{7, 0, 0, 0}); err != nil {
		t.Fatalf("WriteByHandle: %v", err)
	}
	if v := s.Symbols()["MAIN.nCounter"].Value; !bytes.Equal(v, []byte{7, 0, 0, 0}) {
		t.Errorf("table MAIN.nCounter = %v, want 7 LE", v)
	}

	// Raw read and read-by-handle return the new value.
	data, err := c.ReadRaw(ads.IGrpSymValByHnd, h1, 4)
	if err != nil || !bytes.Equal(data, []byte{7, 0, 0, 0}) {
		t.Fatalf("Read = %v, %v; want 7 LE", data, err)
	}
	data, err = c.ReadByHandle(h1, 4)
	if err != nil || !bytes.Equal(data, []byte{7, 0, 0, 0}) {
		t.Fatalf("ReadByHandle = %v, %v; want 7 LE", data, err)
	}

	// Raw write, then typed reads of each symbol type.
	if err := c.WriteRaw(ads.IGrpSymValByHnd, h1, []byte{9, 0, 0, 0}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	v, err := c.Read("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read nCounter: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 9 {
		t.Errorf("Read nCounter = %#v, want int32(9)", v)
	}
	v, err = c.Read("MAIN.byFlag")
	if err != nil {
		t.Fatalf("Read byFlag: %v", err)
	}
	if b, ok := v.(bool); !ok || !b {
		t.Errorf("Read byFlag = %#v, want true", v)
	}
	v, err = c.Read("MAIN.roConst")
	if err != nil {
		t.Fatalf("Read roConst: %v", err)
	}
	if w, ok := v.(uint16); !ok || w != 0x0102 {
		t.Errorf("Read roConst = %#v, want uint16(0x0102)", v)
	}

	// Name and value writes, checked against the table.
	if err := c.WriteByName("MAIN.byFlag", []byte{0}); err != nil {
		t.Fatalf("WriteByName: %v", err)
	}
	if v := s.Symbols()["MAIN.byFlag"].Value; len(v) != 1 || v[0] != 0 {
		t.Errorf("table MAIN.byFlag = %v, want false", v)
	}
	if err := c.Write("MAIN.nCounter", int32(11)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if v := s.Symbols()["MAIN.nCounter"].Value; !bytes.Equal(v, []byte{11, 0, 0, 0}) {
		t.Errorf("table MAIN.nCounter = %v, want 11 LE", v)
	}

	// Read-only symbol: both write paths are denied.
	if err := c.WriteByHandle(h3, []byte{1, 0}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("WriteByHandle read-only = %v, want ErrAccessDenied", err)
	}
	if err := c.Write("MAIN.roConst", uint16(1)); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("Write read-only = %v, want ErrAccessDenied", err)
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
		e, err := c.SymbolInfo(name)
		if err != nil {
			t.Fatalf("SymbolInfo %s: %v", name, err)
		}
		if e.IOffset != want.handle || e.Size != want.size || e.DataType != want.dtype {
			t.Errorf("SymbolInfo %s = %+v, want handle %d size %d type %#x",
				name, e, want.handle, want.size, want.dtype)
		}
	}

	// The listing matches names and handles.
	entries, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if len(entries) != 5 {
		t.Fatalf("ListSymbols = %d entries, want 5", len(entries))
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

	// Unknown symbols: every name-keyed path errors.
	if _, err := c.CreateVariableHandle("MAIN.nope"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("CreateVariableHandle unknown = %v, want ErrSymbolNotFound", err)
	}
	if _, err := c.ReadByName("MAIN.nope", 4); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadByName unknown = %v, want ErrSymbolNotFound", err)
	}
	if err := c.WriteByName("MAIN.nope", []byte{1}); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("WriteByName unknown = %v, want ErrSymbolNotFound", err)
	}

	// Release, then re-resolve: handles are reusable.
	if err := c.DeleteVariableHandle(h1); err != nil {
		t.Fatalf("DeleteVariableHandle: %v", err)
	}
	if h, err := c.CreateVariableHandle("MAIN.nCounter"); err != nil || h != 1 {
		t.Errorf("CreateVariableHandle after release = %d, %v; want 1", h, err)
	}

	// A closed client fails every operation.
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := c.GetState(); !errors.Is(err, ads.ErrClosed) {
		t.Errorf("GetState after Close = %v, want ads.ErrClosed", err)
	}
	if _, err := c.Read("MAIN.nCounter"); !errors.Is(err, ads.ErrClosed) {
		t.Errorf("Read after Close = %v, want ads.ErrClosed", err)
	}
}

func TestClientDialVariants(t *testing.T) {
	netID, err := ads.ParseNetId(routerNetIDStr)
	if err != nil {
		t.Fatalf("parse router netid: %v", err)
	}
	r := startRouter(t, netID)

	// Dial and DialTimeout work against the router.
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
