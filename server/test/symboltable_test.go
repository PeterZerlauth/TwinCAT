package server_test

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

func TestSymbolTableAddGet(t *testing.T) {
	tbl := server.NewSymbolTable()
	sym, err := tbl.Add("MAIN.byByte", symbol.BYTE, []byte{0x2A}, true)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if sym.Handle != 1 {
		t.Errorf("Handle = %d, want 1", sym.Handle)
	}
	if !sym.Writable || sym.Flags&symbol.SymFlagReadOnly != 0 {
		t.Errorf("writable symbol: %+v", sym)
	}

	got, err := tbl.Get("MAIN.byByte")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Name != "MAIN.byByte" || got.DataType != symbol.BYTE || !bytes.Equal(got.Value, []byte{0x2A}) {
		t.Errorf("Get = %+v", got)
	}

	// Read-only symbols carry the READONLY flag (bit 5).
	ro, err := tbl.Add("MAIN.roConst", symbol.WORD, []byte{1, 2}, false)
	if err != nil {
		t.Fatalf("Add ro: %v", err)
	}
	if ro.Handle != 2 {
		t.Errorf("second handle = %d, want 2", ro.Handle)
	}
	if ro.Writable || ro.Flags&symbol.SymFlagReadOnly == 0 {
		t.Errorf("read-only symbol: %+v", ro)
	}

	// Returned symbols are copies.
	got.Value[0] = 0xFF
	again, _ := tbl.Get("MAIN.byByte")
	if again.Value[0] != 0x2A {
		t.Errorf("table state mutated through returned copy: %v", again.Value)
	}
}

func TestSymbolTableAddErrors(t *testing.T) {
	tbl := server.NewSymbolTable()
	if _, err := tbl.Add("ok", symbol.BYTE, []byte{1}, true); err != nil {
		t.Fatalf("Add: %v", err)
	}
	tests := []struct {
		name     string
		symName  string
		dataType uint32
		value    []byte
		want     error
	}{
		{"empty name", "", symbol.BYTE, []byte{1}, ads.ErrDeviceInvalidParam},
		{"duplicate", "ok", symbol.BYTE, []byte{2}, ads.ErrDeviceExists},
		{"empty string", "s", symbol.STRING, nil, ads.ErrDeviceInvalidParam},
		{"odd wstring", "w2", symbol.WSTRING, []byte{1, 2, 3}, ads.ErrDeviceInvalidParam},
		{"void type", "v", symbol.VOID, nil, ads.ErrDeviceInvalidParam},
		{"wrong size", "w", symbol.WORD, []byte{1, 2, 3}, ads.ErrDeviceInvalidParam},
		{"empty value for bool", "e", symbol.BOOL, nil, ads.ErrDeviceInvalidParam},
	}
	for _, tt := range tests {
		_, err := tbl.Add(tt.symName, tt.dataType, tt.value, true)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: Add err = %v, want %v", tt.name, err, tt.want)
		}
	}
}

func TestSymbolTableGetErrors(t *testing.T) {
	tbl := server.NewSymbolTable()
	if _, err := tbl.Get("nope"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("Get unknown: %v", err)
	}
	if _, err := tbl.GetByHandle(0); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("GetByHandle(0): %v", err)
	}
	if _, err := tbl.GetByHandle(99); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("GetByHandle(99): %v", err)
	}
}

// TestSymbolTableStrings pins STRING support.
func TestSymbolTableStrings(t *testing.T) {
	tbl := server.NewSymbolTable()
	s, err := tbl.Add("MAIN.greeting", symbol.STRING, []byte("hello\x00\x00"), true)
	if err != nil {
		t.Fatalf("Add STRING: %v", err)
	}
	if len(s.Value) != 7 || s.Handle != 1 {
		t.Errorf("STRING symbol = %+v, want 7-byte buffer, handle 1", s)
	}
	if _, err := tbl.Add("MAIN.name", symbol.WSTRING, []byte{'h', 0, 'i', 0, 0, 0}, true); err != nil {
		t.Fatalf("Add WSTRING: %v", err)
	}

	// The exact-size write rule still applies to strings.
	if err := tbl.Set("MAIN.greeting", []byte("bye\x00\x00\x00\x00")); err != nil {
		t.Errorf("Set STRING same size: %v", err)
	}
	if err := tbl.Set("MAIN.greeting", []byte("bye\x00\x00\x00")); err == nil {
		t.Errorf("Set STRING wrong size: want error")
	}
	got, err := tbl.Get("MAIN.greeting")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(got.Value, []byte("bye\x00\x00\x00\x00")) {
		t.Errorf("value after Set = %v, want %q", got.Value, "bye\x00\x00\x00\x00")
	}

	// The upload blob reports type names and sizes.
	blob, err := tbl.UploadBlob()
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}
	entries, err := symbol.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 2 || entries[0].Type != "STRING" || entries[1].Type != "WSTRING" {
		t.Errorf("upload entries = %+v, want STRING/WSTRING type names", entries)
	}
	if entries[0].Size != 7 || entries[1].Size != 6 {
		t.Errorf("upload sizes = %d/%d, want 7/6", entries[0].Size, entries[1].Size)
	}

	// A download blob may define string symbols.
	tbl2 := server.NewSymbolTable()
	dl := symbol.EncodeSymbolEntries([]symbol.SymbolEntry{{
		Name: "MAIN.dl", DataType: symbol.STRING, Size: 5,
	}})
	if err := tbl2.Download(dl); err != nil {
		t.Fatalf("Download STRING: %v", err)
	}
	d, err := tbl2.Get("MAIN.dl")
	if err != nil {
		t.Fatalf("Get downloaded: %v", err)
	}
	if len(d.Value) != 5 {
		t.Errorf("downloaded value = %v, want 5 zero bytes", d.Value)
	}

	// An odd-sized WSTRING entry is rejected.
	bad := symbol.EncodeSymbolEntries([]symbol.SymbolEntry{
		{Name: "ok", DataType: symbol.BYTE, Size: 1},
		{Name: "bad", DataType: symbol.WSTRING, Size: 3},
	})
	if err := tbl2.Download(bad); err == nil {
		t.Errorf("Download odd WSTRING: want error")
	}
	if _, err := tbl2.Get("ok"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("bad download was not atomic: ok registered = %v", err)
	}
}

// TestSymbolTableBigType pins BIGTYPE support.
func TestSymbolTableBigType(t *testing.T) {
	tbl := server.NewSymbolTable()
	s, err := tbl.Add("MAIN.point", symbol.BIGTYPE, []byte{0x01, 0x02, 0x03, 0x04}, true)
	if err != nil {
		t.Fatalf("Add BIGTYPE: %v", err)
	}
	if len(s.Value) != 4 || s.Handle != 1 {
		t.Errorf("BIGTYPE symbol = %+v, want 4-byte value, handle 1", s)
	}

	// An empty BIGTYPE is valid.
	if _, err := tbl.Add("MAIN.empty", symbol.BIGTYPE, nil, true); err != nil {
		t.Errorf("Add empty BIGTYPE: %v", err)
	}

	// The exact-size write rule still applies.
	if err := tbl.Set("MAIN.point", []byte{9, 9, 9, 9}); err != nil {
		t.Errorf("Set same size: %v", err)
	}
	got, err := tbl.Get("MAIN.point")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(got.Value, []byte{9, 9, 9, 9}) {
		t.Errorf("value after Set = %v, want [9 9 9 9]", got.Value)
	}
	if err := tbl.Set("MAIN.point", []byte{1, 2, 3}); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("Set wrong size: %v, want ErrDeviceInvalidParam", err)
	}

	// Read-only symbols reject writes like every other type.
	ro, err := tbl.Add("MAIN.ro", symbol.BIGTYPE, []byte{1, 2}, false)
	if err != nil {
		t.Fatalf("Add read-only BIGTYPE: %v", err)
	}
	if ro.Writable {
		t.Error("read-only symbol reports Writable")
	}
	if err := tbl.Set("MAIN.ro", []byte{3, 4}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("Set read-only: %v, want ErrAccessDenied", err)
	}

	// The upload blob reports BIGTYPE names/sizes.
	blob, err := tbl.UploadBlob()
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}
	entries, err := symbol.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("upload entries = %d, want 3", len(entries))
	}
	for _, e := range entries {
		if e.DataType != symbol.BIGTYPE || e.Type != "BIGTYPE" {
			t.Errorf("upload entry %+v, want BIGTYPE", e)
		}
	}
	if entries[0].Size != 4 || entries[1].Size != 0 || entries[2].Size != 2 {
		t.Errorf("upload sizes = %d/%d/%d, want 4/0/2",
			entries[0].Size, entries[1].Size, entries[2].Size)
	}

	// A download blob may define BIGTYPE symbols.
	tbl2 := server.NewSymbolTable()
	dl := symbol.EncodeSymbolEntries([]symbol.SymbolEntry{{
		Name: "MAIN.dl", DataType: symbol.BIGTYPE, Size: 6,
	}})
	if err := tbl2.Download(dl); err != nil {
		t.Fatalf("Download BIGTYPE: %v", err)
	}
	d, err := tbl2.Get("MAIN.dl")
	if err != nil {
		t.Fatalf("Get downloaded: %v", err)
	}
	if len(d.Value) != 6 {
		t.Errorf("downloaded value = %v, want 6 zero bytes", d.Value)
	}
}

// TestSymbolTableRelease pins stable handles.
func TestSymbolTableRelease(t *testing.T) {
	tbl := server.NewSymbolTable()
	if _, err := tbl.Add("a", symbol.BYTE, []byte{1}, true); err != nil {
		t.Fatal(err)
	}
	if err := tbl.Release(1); err != nil {
		t.Errorf("Release(1): %v", err)
	}
	if _, err := tbl.GetByHandle(1); err != nil {
		t.Errorf("symbol must stay reachable after Release: %v", err)
	}
	if err := tbl.Release(2); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("Release(2): %v", err)
	}
}

func TestSymbolTableSet(t *testing.T) {
	tbl := server.NewSymbolTable()
	if _, err := tbl.Add("rw", symbol.DINT, []byte{1, 0, 0, 0}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Add("ro", symbol.DINT, []byte{1, 0, 0, 0}, false); err != nil {
		t.Fatal(err)
	}

	if err := tbl.Set("rw", []byte{2, 0, 0, 0}); err != nil {
		t.Fatalf("Set writable: %v", err)
	}
	got, _ := tbl.Get("rw")
	if !bytes.Equal(got.Value, []byte{2, 0, 0, 0}) {
		t.Errorf("value after Set = %v", got.Value)
	}

	if err := tbl.Set("ro", []byte{2, 0, 0, 0}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("Set read-only: %v", err)
	}
	if err := tbl.Set("missing", []byte{0}); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("Set unknown: %v", err)
	}
	if err := tbl.Set("rw", []byte{1, 2}); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("Set wrong size: %v", err)
	}
}

func TestSymbolTableReadWrite(t *testing.T) {
	tbl := server.NewSymbolTable()
	if _, err := tbl.Add("ctr", symbol.WORD, []byte{10, 0}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Add("ro", symbol.WORD, []byte{1, 0}, false); err != nil {
		t.Fatal(err)
	}

	out, err := tbl.ReadWrite("ctr", []byte{42, 0})
	if err != nil {
		t.Fatalf("ReadWrite: %v", err)
	}
	if !bytes.Equal(out, []byte{42, 0}) {
		t.Errorf("ReadWrite returned post-write value %v", out)
	}
	got, _ := tbl.Get("ctr")
	if !bytes.Equal(got.Value, []byte{42, 0}) {
		t.Errorf("table after ReadWrite = %v", got.Value)
	}

	if _, err := tbl.ReadWrite("ro", []byte{2, 0}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("ReadWrite read-only: %v", err)
	}
	if _, err := tbl.ReadWrite("missing", []byte{2, 0}); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadWrite unknown: %v", err)
	}
	if _, err := tbl.ReadWrite("ctr", []byte{1}); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("ReadWrite wrong size: %v", err)
	}
}

// TestSymbolTableUploadBlobRoundTrip checks the blob.
func TestSymbolTableUploadBlobRoundTrip(t *testing.T) {
	tbl := server.NewSymbolTable()
	want := []struct {
		name     string
		dataType uint32
		typeName string
		value    []byte
		writable bool
	}{
		{"MAIN.byByte", symbol.BYTE, "BYTE", []byte{0xAB}, true},
		{"MAIN.iInt", symbol.INT, "INT", []byte{0x34, 0x12}, true},
		{"MAIN.bBool", symbol.BOOL, "BOOL", []byte{1}, false},
		{"MAIN.rReal", symbol.REAL, "REAL", []byte{0, 0, 0x80, 0x3F}, true},
	}
	for _, w := range want {
		if _, err := tbl.Add(w.name, w.dataType, w.value, w.writable); err != nil {
			t.Fatalf("Add %s: %v", w.name, err)
		}
	}

	blob, err := tbl.UploadBlob()
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}
	entries, err := symbol.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries, want %d", len(entries), len(want))
	}
	for i, e := range entries {
		w := want[i]
		if e.Name != w.name {
			t.Errorf("entry %d: Name = %q, want %q", i, e.Name, w.name)
		}
		if e.DataType != w.dataType {
			t.Errorf("entry %s: DataType = 0x%X, want 0x%X", e.Name, e.DataType, w.dataType)
		}
		if e.Type != w.typeName {
			t.Errorf("entry %s: Type = %q, want %q", e.Name, e.Type, w.typeName)
		}
		if e.IGroup != ads.IGrpSymValByHnd {
			t.Errorf("entry %s: IGroup = 0x%X, want 0xF005", e.Name, e.IGroup)
		}
		if int(e.IOffset) != i+1 {
			t.Errorf("entry %s: IOffset = %d, want %d", e.Name, e.IOffset, i+1)
		}
		if int(e.Size) != len(w.value) {
			t.Errorf("entry %s: Size = %d, want %d", e.Name, e.Size, len(w.value))
		}
		ro := e.Flags&symbol.SymFlagReadOnly != 0
		if ro == w.writable {
			t.Errorf("entry %s: READONLY flag = %v, writable = %v", e.Name, ro, w.writable)
		}
		if e.Comment != "" {
			t.Errorf("entry %s: Comment = %q, want empty", e.Name, e.Comment)
		}
	}
}

func TestSymbolTableUploadInfo(t *testing.T) {
	tbl := server.NewSymbolTable()
	if _, err := tbl.Add("a", symbol.BYTE, []byte{1}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Add("b", symbol.DWORD, []byte{1, 2, 3, 4}, true); err != nil {
		t.Fatal(err)
	}
	count, size := tbl.UploadInfo()
	if count != 2 {
		t.Errorf("count = %d, want 2", count)
	}
	blob, _ := tbl.UploadBlob()
	if int(size) != len(blob) {
		t.Errorf("size = %d, want %d (len(UploadBlob))", size, len(blob))
	}
}

func TestSymbolTableInfoByName(t *testing.T) {
	tbl := server.NewSymbolTable()
	if _, err := tbl.Add("a", symbol.WORD, []byte{1, 2}, true); err != nil {
		t.Fatal(err)
	}
	entry, err := tbl.InfoByName("a")
	if err != nil {
		t.Fatalf("InfoByName: %v", err)
	}
	entries, err := symbol.ParseSymbolEntries(entry)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "a" || entries[0].Type != "WORD" {
		t.Errorf("InfoByName entries = %+v", entries)
	}
	if _, err := tbl.InfoByName("missing"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("InfoByName unknown: %v", err)
	}
}

// TestSymbolTableConcurrent hammers the table.
func TestSymbolTableConcurrent(t *testing.T) {
	tbl := server.NewSymbolTable()
	if _, err := tbl.Add("counter", symbol.DWORD, []byte{0, 0, 0, 0}, true); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = tbl.Set("counter", []byte{byte(j), 0, 0, 0})
				_, _ = tbl.Get("counter")
				_, _ = tbl.UploadInfo()
				_, _ = tbl.UploadBlob()
			}
		}()
	}
	wg.Wait()
}

// TestSymbolTableTypeName verifies custom type names.
func TestSymbolTableTypeName(t *testing.T) {
	tbl := server.NewSymbolTable()
	if _, err := tbl.AddWithTypeName("MAIN.gear", symbol.DINT, "E_Gear", []byte{1, 0, 0, 0}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Add("MAIN.plain", symbol.DINT, []byte{2, 0, 0, 0}, true); err != nil {
		t.Fatal(err)
	}

	entry, err := tbl.InfoByName("MAIN.gear")
	if err != nil {
		t.Fatalf("InfoByName: %v", err)
	}
	entries, err := symbol.ParseSymbolEntries(entry)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].Type != "E_Gear" {
		t.Errorf("InfoByName entries = %+v, want type E_Gear", entries)
	}
	if entries[0].DataType != symbol.DINT {
		t.Errorf("InfoByName dataType = %#x, want DINT", entries[0].DataType)
	}

	blob, err := tbl.UploadBlob()
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}
	uploaded, err := symbol.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(uploaded) != 2 {
		t.Fatalf("upload entries = %d, want 2", len(uploaded))
	}
	if uploaded[0].Type != "E_Gear" {
		t.Errorf("upload[0].Type = %q, want E_Gear", uploaded[0].Type)
	}
	if uploaded[1].Type != "DINT" {
		t.Errorf("upload[1].Type = %q, want derived DINT", uploaded[1].Type)
	}
}

// TestSymbolTableDownloadTypeName round-trips names.
func TestSymbolTableDownloadTypeName(t *testing.T) {
	src := server.NewSymbolTable()
	if _, err := src.AddWithTypeName("MAIN.gear", symbol.DINT, "E_Gear", []byte{1, 0, 0, 0}, true); err != nil {
		t.Fatal(err)
	}
	blob, err := src.UploadBlob()
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}

	dst := server.NewSymbolTable()
	if err := dst.Download(blob); err != nil {
		t.Fatalf("Download: %v", err)
	}
	entry, err := dst.InfoByName("MAIN.gear")
	if err != nil {
		t.Fatalf("InfoByName: %v", err)
	}
	entries, err := symbol.ParseSymbolEntries(entry)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].Type != "E_Gear" {
		t.Errorf("downloaded entries = %+v, want type E_Gear", entries)
	}
}

// TestServerAddSymbolWithTypeName covers the
// Server-level wrapper with an explicit PLC type name.
func TestServerAddSymbolWithTypeName(t *testing.T) {
	s := server.NewServer("TESTSERVER", 853)
	if err := s.AddSymbolWithTypeName("MAIN.eState", symbol.INT, "E_State", []byte{2, 0}); err != nil {
		t.Fatalf("AddSymbolWithTypeName: %v", err)
	}
	got, err := s.Table().Get("MAIN.eState")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.TypeName != "E_State" {
		t.Errorf("TypeName = %q, want E_State", got.TypeName)
	}
	if !got.Writable {
		t.Error("symbol should be writable")
	}
	if err := s.AddSymbolWithTypeName("MAIN.eState", symbol.INT, "E_State", []byte{1, 0}); err == nil {
		t.Error("duplicate symbol: want error")
	}
}

// TestSymbolTableAttributes covers PLC attribute storage,
// the upload blob section, and the SetAttributes API.
func TestSymbolTableAttributes(t *testing.T) {
	tbl := server.NewSymbolTable()
	if _, err := tbl.Add("LREAL_CONST.NAN", symbol.LREAL, []byte{0, 0, 0, 0, 0, 0, 0, 0}, false); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := tbl.Add("MAIN.b", symbol.BOOL, []byte{1}, true); err != nil {
		t.Fatalf("Add: %v", err)
	}

	attrs := []symbol.DataTypeAttribute{
		{Name: "TcContextName", Value: "PlcTask"},
		{Name: "const_runtime_replaced"},
	}
	if err := tbl.SetAttributes("MAIN.b", attrs); err != nil {
		t.Fatalf("SetAttributes: %v", err)
	}

	// Get returns a deep copy: mutating it must not stick.
	got, err := tbl.Get("MAIN.b")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(got.Attributes) != 2 || got.Attributes[0].Name != "TcContextName" {
		t.Fatalf("attributes = %+v", got.Attributes)
	}
	got.Attributes[0].Value = "hacked"
	again, _ := tbl.Get("MAIN.b")
	if again.Attributes[0].Value != "PlcTask" {
		t.Errorf("clone aliasing: value = %q", again.Attributes[0].Value)
	}

	// The upload blob carries the attribute section.
	blob, err := tbl.UploadBlob()
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}
	entries, err := symbol.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if len(entries[0].Attributes) != 0 {
		t.Errorf("untouched symbol has attributes: %+v", entries[0])
	}
	e := entries[1]
	if e.Flags&symbol.SymFlagAttributes == 0 {
		t.Errorf("flags = 0x%X, want SymFlagAttributes set", e.Flags)
	}
	if len(e.Attributes) != 2 || e.Attributes[0] != (symbol.DataTypeAttribute{Name: "TcContextName", Value: "PlcTask"}) ||
		e.Attributes[1] != (symbol.DataTypeAttribute{Name: "const_runtime_replaced"}) {
		t.Errorf("upload attributes = %+v", e.Attributes)
	}

	// An empty slice clears the attributes again.
	if err := tbl.SetAttributes("MAIN.b", nil); err != nil {
		t.Fatalf("SetAttributes nil: %v", err)
	}
	cleared, _ := tbl.Get("MAIN.b")
	if len(cleared.Attributes) != 0 {
		t.Errorf("after clear: %+v", cleared.Attributes)
	}
	if err := tbl.SetAttributes("MAIN.b", attrs); err != nil {
		t.Fatalf("SetAttributes restore: %v", err)
	}

	// Error paths.
	if err := tbl.SetAttributes("MAIN.nope", attrs); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("unknown symbol: %v, want ErrSymbolNotFound", err)
	}
	long := symbol.DataTypeAttribute{Name: string(make([]byte, 256))}
	if err := tbl.SetAttributes("MAIN.b", []symbol.DataTypeAttribute{long}); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("256-byte name: %v, want ErrDeviceInvalidParam", err)
	}
	longVal := symbol.DataTypeAttribute{Name: "k", Value: string(make([]byte, 256))}
	if err := tbl.SetAttributes("MAIN.b", []symbol.DataTypeAttribute{longVal}); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("256-byte value: %v, want ErrDeviceInvalidParam", err)
	}
	// The failed calls left the table untouched.
	kept, _ := tbl.Get("MAIN.b")
	if len(kept.Attributes) != 2 {
		t.Errorf("attributes after failed sets = %+v", kept.Attributes)
	}

	// Download carries attributes through and replaces
	// them on an existing symbol.
	dl := symbol.EncodeSymbolEntries([]symbol.SymbolEntry{
		{Name: "MAIN.dl", DataType: symbol.DINT, Size: 4,
			Attributes: []symbol.DataTypeAttribute{{Name: "a", Value: "1"}}},
	})
	if err := tbl.Download(dl); err != nil {
		t.Fatalf("Download: %v", err)
	}
	d, err := tbl.Get("MAIN.dl")
	if err != nil {
		t.Fatalf("Get downloaded: %v", err)
	}
	if len(d.Attributes) != 1 || d.Attributes[0].Name != "a" || d.Attributes[0].Value != "1" {
		t.Errorf("downloaded attributes = %+v", d.Attributes)
	}
	dl2 := symbol.EncodeSymbolEntries([]symbol.SymbolEntry{
		{Name: "MAIN.dl", DataType: symbol.DINT, Size: 4,
			Attributes: []symbol.DataTypeAttribute{{Name: "b", Value: "2"}}},
	})
	if err := tbl.Download(dl2); err != nil {
		t.Fatalf("Download update: %v", err)
	}
	d2, _ := tbl.Get("MAIN.dl")
	if len(d2.Attributes) != 1 || d2.Attributes[0].Name != "b" {
		t.Errorf("updated attributes = %+v", d2.Attributes)
	}
}
