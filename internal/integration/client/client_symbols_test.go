package integration

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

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

	handle, err := c.CreateHandle("MAIN.nCounter")
	if err != nil {
		t.Fatalf("CreateHandle: %v", err)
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
	v, err := c.ReadAny("MAIN.nCounter")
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
	v, err := c.ReadAny("MAIN.greeting")
	if err != nil {
		t.Fatalf("Read STRING: %v", err)
	}
	if str, ok := v.(string); !ok || str != "hello" {
		t.Errorf("Read STRING = %#v, want \"hello\"", v)
	}
	v, err = c.ReadAny("MAIN.wname")
	if err != nil {
		t.Fatalf("Read WSTRING: %v", err)
	}
	if str, ok := v.(string); !ok || str != "hi" {
		t.Errorf("Read WSTRING = %#v, want \"hi\"", v)
	}

	// Typed writes encode into the fixed buffer;
	// the table holds the exact wire bytes.
	if err := c.WriteAny("MAIN.greeting", "bye"); err != nil {
		t.Fatalf("Write STRING: %v", err)
	}
	sym, err := s.Table().Get("MAIN.greeting")
	if err != nil {
		t.Fatalf("table Get: %v", err)
	}
	if want := []byte("bye\x00\x00\x00\x00"); !bytes.Equal(sym.Value, want) {
		t.Errorf("server STRING value = %v, want %q", sym.Value, want)
	}
	v, err = c.ReadAny("MAIN.greeting")
	if err != nil {
		t.Fatalf("re-read STRING: %v", err)
	}
	if str, ok := v.(string); !ok || str != "bye" {
		t.Errorf("re-read STRING = %#v, want \"bye\"", v)
	}

	if err := c.WriteAny("MAIN.wname", "ho"); err != nil {
		t.Fatalf("Write WSTRING: %v", err)
	}
	sym, err = s.Table().Get("MAIN.wname")
	if err != nil {
		t.Fatalf("table Get: %v", err)
	}
	if want := []byte{0x68, 0x00, 0x6F, 0x00, 0x00, 0x00}; !bytes.Equal(sym.Value, want) {
		t.Errorf("server WSTRING value = %v, want %v (\"ho\" UTF-16LE + NUL)", sym.Value, want)
	}
	v, err = c.ReadAny("MAIN.wname")
	if err != nil {
		t.Fatalf("re-read WSTRING: %v", err)
	}
	if str, ok := v.(string); !ok || str != "ho" {
		t.Errorf("re-read WSTRING = %#v, want \"ho\"", v)
	}

	// Over-long text is rejected before the wire.
	if err := c.WriteAny("MAIN.greeting", "toolong!"); err == nil {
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
			if e.DataType != symbol.STRING || e.Type != "STRING" || e.Size != 7 {
				t.Errorf("greeting entry = %+v, want STRING size 7", e)
			}
		case "MAIN.wname":
			if e.DataType != symbol.WSTRING || e.Type != "WSTRING" || e.Size != 6 {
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
	if _, err := tbl.Add("MAIN.pt", symbol.BIGTYPE, []byte{1, 2, 3, 4}, true); err != nil {
		t.Fatalf("Add MAIN.pt: %v", err)
	}
	if _, err := tbl.Add("MAIN.roPt", symbol.BIGTYPE, []byte{0xAA, 0xBB}, false); err != nil {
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
	v, err := c.ReadAny("MAIN.pt")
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
	if err := c.WriteAny("MAIN.pt", []byte{5, 6, 7, 8}); err != nil {
		t.Fatalf("Write BIGTYPE: %v", err)
	}
	sym, err := s.Table().Get("MAIN.pt")
	if err != nil {
		t.Fatalf("table Get: %v", err)
	}
	if !bytes.Equal(sym.Value, []byte{5, 6, 7, 8}) {
		t.Errorf("server BIGTYPE value = %x, want 05060708", sym.Value)
	}
	v, err = c.ReadAny("MAIN.pt")
	if err != nil {
		t.Fatalf("re-read BIGTYPE: %v", err)
	}
	if b, ok := v.([]byte); !ok || !bytes.Equal(b, []byte{5, 6, 7, 8}) {
		t.Errorf("re-read BIGTYPE = %#v, want [5 6 7 8]", v)
	}

	// A wrong-length image fails before the wire.
	if err := c.WriteAny("MAIN.pt", []byte{1, 2}); err == nil {
		t.Error("Write of a short BIGTYPE image should fail")
	}

	// Read-only BIGTYPE symbols reject writes.
	if err := c.WriteAny("MAIN.roPt", []byte{1, 2}); !errors.Is(err, ads.ErrAccessDenied) {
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
		if e.DataType != symbol.BIGTYPE || e.Type != "BIGTYPE" {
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
	if err := c.Write(ads.IGrpSymValByName, 0, payload); err != nil {
		t.Fatalf("Write 0xF004: %v", err)
	}
	v, err := c.ReadAny("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read nCounter: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 7 {
		t.Errorf("Read nCounter = %#v, want int32(7)", v)
	}

	// The table rules apply like on the handle path.
	ro := append([]byte("MAIN.roConst\x00"), 0, 0)
	if err := c.Write(ads.IGrpSymValByName, 0, ro); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("write-by-name read-only: err = %v, want ErrAccessDenied", err)
	}
	unknown := append([]byte("MAIN.nope\x00"), 1)
	if err := c.Write(ads.IGrpSymValByName, 0, unknown); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("write-by-name unknown: err = %v, want ErrSymbolNotFound", err)
	}
	short := append([]byte("MAIN.nCounter\x00"), 1, 2)
	if err := c.Write(ads.IGrpSymValByName, 0, short); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("write-by-name wrong size: err = %v, want ErrDeviceInvalidParam", err)
	}
	noNUL := []byte("MAIN.nCounter")
	if err := c.Write(ads.IGrpSymValByName, 0, noNUL); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("write-by-name missing NUL: err = %v, want ErrDeviceInvalidParam", err)
	}
}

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
	fresh := []symbol.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 100, Size: 4, DataType: symbol.DINT, Name: "MAIN.dlNew", Type: "DINT"},
	}
	if err := c.DownloadSymbols(fresh); err != nil {
		t.Fatalf("DownloadSymbols: %v", err)
	}
	info, err := c.ReadSymbol("MAIN.dlNew")
	if err != nil {
		t.Fatalf("ReadSymbol after download: %v", err)
	}
	if info.Name != "MAIN.dlNew" || info.DataType != symbol.DINT || info.Size != 4 {
		t.Errorf("info after download = %+v", info)
	}
	v, err := c.ReadAny("MAIN.dlNew")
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
	ro := []symbol.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 101, Size: 4, DataType: symbol.DINT, Name: "MAIN.dlRO", Type: "DINT", Flags: symbol.SymFlagReadOnly},
	}
	if err := c.DownloadSymbols(ro); err != nil {
		t.Fatalf("DownloadSymbols(read-only): %v", err)
	}
	if err := c.WriteAny("MAIN.dlRO", int32(7)); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("write to read-only download = %v, want ErrAccessDenied", err)
	}

	// Re-download at the same size keeps the value.
	if err := c.WriteAny("MAIN.nCounter", int32(99)); err != nil {
		t.Fatalf("Write MAIN.nCounter: %v", err)
	}
	again := []symbol.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 1, Size: 4, DataType: symbol.DINT, Name: "MAIN.nCounter", Type: "DINT"},
	}
	if err := c.DownloadSymbols(again); err != nil {
		t.Fatalf("re-download: %v", err)
	}
	v, err = c.ReadAny("MAIN.nCounter")
	if err != nil {
		t.Fatalf("Read after re-download: %v", err)
	}
	if v != int32(99) {
		t.Errorf("value after re-download = %v, want int32(99)", v)
	}

	// A bad definition fails the whole download.
	bad := []symbol.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 102, Size: 3, DataType: symbol.DINT, Name: "MAIN.dlBad", Type: "DINT"},
	}
	if err := c.DownloadSymbols(bad); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("DownloadSymbols(size mismatch) = %v, want ErrDeviceInvalidParam", err)
	}
}
