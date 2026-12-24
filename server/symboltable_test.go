package server

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

func TestSymbolTableAddGet(t *testing.T) {
	tbl := NewSymbolTable()
	sym, err := tbl.Add("MAIN.byByte", ads.DTByte, []byte{0x2A}, true)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if sym.Handle != 1 {
		t.Errorf("Handle = %d, want 1", sym.Handle)
	}
	if !sym.Writable || sym.Flags&ads.SymFlagReadOnly != 0 {
		t.Errorf("writable symbol: %+v", sym)
	}

	got, err := tbl.Get("MAIN.byByte")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Name != "MAIN.byByte" || got.DataType != ads.DTByte || !bytes.Equal(got.Value, []byte{0x2A}) {
		t.Errorf("Get = %+v", got)
	}

	// Read-only symbols carry the READONLY flag (bit 5).
	ro, err := tbl.Add("MAIN.roConst", ads.DTWord, []byte{1, 2}, false)
	if err != nil {
		t.Fatalf("Add ro: %v", err)
	}
	if ro.Handle != 2 {
		t.Errorf("second handle = %d, want 2", ro.Handle)
	}
	if ro.Writable || ro.Flags&ads.SymFlagReadOnly == 0 {
		t.Errorf("read-only symbol: %+v", ro)
	}

	// Returned symbols are copies: mutating them must not affect the table.
	got.Value[0] = 0xFF
	again, _ := tbl.Get("MAIN.byByte")
	if again.Value[0] != 0x2A {
		t.Errorf("table state mutated through returned copy: %v", again.Value)
	}
}

func TestSymbolTableAddErrors(t *testing.T) {
	tbl := NewSymbolTable()
	if _, err := tbl.Add("ok", ads.DTByte, []byte{1}, true); err != nil {
		t.Fatalf("Add: %v", err)
	}
	tests := []struct {
		name     string
		symName  string
		dataType uint32
		value    []byte
		want     error
	}{
		{"empty name", "", ads.DTByte, []byte{1}, ads.ErrDeviceInvalidParam},
		{"duplicate", "ok", ads.DTByte, []byte{2}, ads.ErrDeviceExists},
		{"empty string", "s", ads.DTString, nil, ads.ErrDeviceInvalidParam},
		{"odd wstring", "w2", ads.DTWString, []byte{1, 2, 3}, ads.ErrDeviceInvalidParam},
		{"void type", "v", ads.DTVoid, nil, ads.ErrDeviceInvalidParam},
		{"wrong size", "w", ads.DTWord, []byte{1, 2, 3}, ads.ErrDeviceInvalidParam},
		{"empty value for bool", "e", ads.DTBool, nil, ads.ErrDeviceInvalidParam},
	}
	for _, tt := range tests {
		_, err := tbl.Add(tt.symName, tt.dataType, tt.value, true)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: Add err = %v, want %v", tt.name, err, tt.want)
		}
	}
}

func TestSymbolTableGetErrors(t *testing.T) {
	tbl := NewSymbolTable()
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

// TestSymbolTableStrings pins the STRING/WSTRING support: the buffer the
// caller supplies IS the symbol's wire size (no length header on the
// wire), the exact-size write rule still applies, the upload blob carries
// the PLC type names, and a download blob may define string symbols.
func TestSymbolTableStrings(t *testing.T) {
	tbl := NewSymbolTable()
	s, err := tbl.Add("MAIN.greeting", ads.DTString, []byte("hello\x00\x00"), true)
	if err != nil {
		t.Fatalf("Add STRING: %v", err)
	}
	if len(s.Value) != 7 || s.Handle != 1 {
		t.Errorf("STRING symbol = %+v, want 7-byte buffer, handle 1", s)
	}
	if _, err := tbl.Add("MAIN.name", ads.DTWString, []byte{'h', 0, 'i', 0, 0, 0}, true); err != nil {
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

	// The upload blob reports the PLC type names and buffer sizes.
	blob, err := tbl.UploadBlob()
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}
	entries, err := ads.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 2 || entries[0].Type != "STRING" || entries[1].Type != "WSTRING" {
		t.Errorf("upload entries = %+v, want STRING/WSTRING type names", entries)
	}
	if entries[0].Size != 7 || entries[1].Size != 6 {
		t.Errorf("upload sizes = %d/%d, want 7/6", entries[0].Size, entries[1].Size)
	}

	// A download blob may define string symbols at their declared size.
	tbl2 := NewSymbolTable()
	dl := ads.EncodeSymbolEntries([]ads.SymbolEntry{{
		Name: "MAIN.dl", DataType: ads.DTString, Size: 5,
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

	// A blob with an odd-sized WSTRING entry is rejected atomically.
	bad := ads.EncodeSymbolEntries([]ads.SymbolEntry{
		{Name: "ok", DataType: ads.DTByte, Size: 1},
		{Name: "bad", DataType: ads.DTWString, Size: 3},
	})
	if err := tbl2.Download(bad); err == nil {
		t.Errorf("Download odd WSTRING: want error")
	}
	if _, err := tbl2.Get("ok"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("bad download was not atomic: ok registered = %v", err)
	}
}

// TestSymbolTableBigType pins the BIGTYPE (struct/array/user-defined)
// support: the value is the raw little-endian memory image and its length
// IS the symbol's wire size (any length ≥ 0, like the strings — but with
// no NUL/even-size constraint, the server never interprets the bytes). The
// exact-size write rule still applies, the upload blob reports the BIGTYPE
// type name and buffer size, and a download blob may define BIGTYPE
// symbols at their declared size.
func TestSymbolTableBigType(t *testing.T) {
	tbl := NewSymbolTable()
	s, err := tbl.Add("MAIN.point", ads.DTBigType, []byte{0x01, 0x02, 0x03, 0x04}, true)
	if err != nil {
		t.Fatalf("Add BIGTYPE: %v", err)
	}
	if len(s.Value) != 4 || s.Handle != 1 {
		t.Errorf("BIGTYPE symbol = %+v, want 4-byte value, handle 1", s)
	}

	// An empty BIGTYPE (zero-sized struct) is a valid definition.
	if _, err := tbl.Add("MAIN.empty", ads.DTBigType, nil, true); err != nil {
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
	ro, err := tbl.Add("MAIN.ro", ads.DTBigType, []byte{1, 2}, false)
	if err != nil {
		t.Fatalf("Add read-only BIGTYPE: %v", err)
	}
	if ro.Writable {
		t.Error("read-only symbol reports Writable")
	}
	if err := tbl.Set("MAIN.ro", []byte{3, 4}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("Set read-only: %v, want ErrAccessDenied", err)
	}

	// The upload blob reports the BIGTYPE type name and buffer sizes.
	blob, err := tbl.UploadBlob()
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}
	entries, err := ads.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("upload entries = %d, want 3", len(entries))
	}
	for _, e := range entries {
		if e.DataType != ads.DTBigType || e.Type != "BIGTYPE" {
			t.Errorf("upload entry %+v, want BIGTYPE", e)
		}
	}
	if entries[0].Size != 4 || entries[1].Size != 0 || entries[2].Size != 2 {
		t.Errorf("upload sizes = %d/%d/%d, want 4/0/2",
			entries[0].Size, entries[1].Size, entries[2].Size)
	}

	// A download blob may define BIGTYPE symbols at their declared size.
	tbl2 := NewSymbolTable()
	dl := ads.EncodeSymbolEntries([]ads.SymbolEntry{{
		Name: "MAIN.dl", DataType: ads.DTBigType, Size: 6,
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

// TestSymbolTableRelease pins the stable-handle decision: releasing a
// handle is a no-op for known handles (the symbol stays reachable) and
// fails for unknown ones.
func TestSymbolTableRelease(t *testing.T) {
	tbl := NewSymbolTable()
	if _, err := tbl.Add("a", ads.DTByte, []byte{1}, true); err != nil {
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
	tbl := NewSymbolTable()
	if _, err := tbl.Add("rw", ads.DTDInt, []byte{1, 0, 0, 0}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Add("ro", ads.DTDInt, []byte{1, 0, 0, 0}, false); err != nil {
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
	tbl := NewSymbolTable()
	if _, err := tbl.Add("ctr", ads.DTWord, []byte{10, 0}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Add("ro", ads.DTWord, []byte{1, 0}, false); err != nil {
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

// TestSymbolTableUploadBlobRoundTrip is the contract test for the blob
// format: what UploadBlob produces must parse back through
// ads.ParseSymbolEntries (the single source of truth for the format) with
// every field intact, including the (IGrpSymValByHnd, handle) value-access
// pair the runtime handler must accept.
func TestSymbolTableUploadBlobRoundTrip(t *testing.T) {
	tbl := NewSymbolTable()
	want := []struct {
		name     string
		dataType uint32
		typeName string
		value    []byte
		writable bool
	}{
		{"MAIN.byByte", ads.DTByte, "BYTE", []byte{0xAB}, true},
		{"MAIN.iInt", ads.DTInt, "INT", []byte{0x34, 0x12}, true},
		{"MAIN.bBool", ads.DTBool, "BOOL", []byte{1}, false},
		{"MAIN.rReal", ads.DTReal, "REAL", []byte{0, 0, 0x80, 0x3F}, true},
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
	entries, err := ads.ParseSymbolEntries(blob)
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
		ro := e.Flags&ads.SymFlagReadOnly != 0
		if ro == w.writable {
			t.Errorf("entry %s: READONLY flag = %v, writable = %v", e.Name, ro, w.writable)
		}
		if e.Comment != "" {
			t.Errorf("entry %s: Comment = %q, want empty", e.Name, e.Comment)
		}
	}
}

func TestSymbolTableUploadInfo(t *testing.T) {
	tbl := NewSymbolTable()
	if _, err := tbl.Add("a", ads.DTByte, []byte{1}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Add("b", ads.DTDWord, []byte{1, 2, 3, 4}, true); err != nil {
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
	tbl := NewSymbolTable()
	if _, err := tbl.Add("a", ads.DTWord, []byte{1, 2}, true); err != nil {
		t.Fatal(err)
	}
	entry, err := tbl.InfoByName("a")
	if err != nil {
		t.Fatalf("InfoByName: %v", err)
	}
	entries, err := ads.ParseSymbolEntries(entry)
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

// TestSymbolTableConcurrent hammers the table from several goroutines so
// the race detector can confirm the mutex discipline.
func TestSymbolTableConcurrent(t *testing.T) {
	tbl := NewSymbolTable()
	if _, err := tbl.Add("counter", ads.DTDWord, []byte{0, 0, 0, 0}, true); err != nil {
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

// TestSymbolTableTypeName verifies the optional TypeName extension: a symbol
// added via AddWithTypeName reports its custom PLC type name (e.g. an enum
// name such as "E_Gear") in its wire entries, while plain Add keeps deriving
// the built-in type name from the data-type code. TwinCAT enum declarations
// carry compile-time attributes ({attribute 'qualified_only'},
// {attribute 'strict'}) that never cross the wire; the base type code plus
// the enum's type name is exactly what a real target reports.
func TestSymbolTableTypeName(t *testing.T) {
	tbl := NewSymbolTable()
	if _, err := tbl.AddWithTypeName("MAIN.gear", ads.DTDInt, "E_Gear", []byte{1, 0, 0, 0}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Add("MAIN.plain", ads.DTDInt, []byte{2, 0, 0, 0}, true); err != nil {
		t.Fatal(err)
	}

	entry, err := tbl.InfoByName("MAIN.gear")
	if err != nil {
		t.Fatalf("InfoByName: %v", err)
	}
	entries, err := ads.ParseSymbolEntries(entry)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].Type != "E_Gear" {
		t.Errorf("InfoByName entries = %+v, want type E_Gear", entries)
	}
	if entries[0].DataType != ads.DTDInt {
		t.Errorf("InfoByName dataType = %#x, want DTDInt", entries[0].DataType)
	}

	blob, err := tbl.UploadBlob()
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}
	uploaded, err := ads.ParseSymbolEntries(blob)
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

// TestSymbolTableDownloadTypeName verifies an upload→download round trip
// preserves wire type names: an enum symbol stays an enum symbol on the
// receiving table.
func TestSymbolTableDownloadTypeName(t *testing.T) {
	src := NewSymbolTable()
	if _, err := src.AddWithTypeName("MAIN.gear", ads.DTDInt, "E_Gear", []byte{1, 0, 0, 0}, true); err != nil {
		t.Fatal(err)
	}
	blob, err := src.UploadBlob()
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}

	dst := NewSymbolTable()
	if err := dst.Download(blob); err != nil {
		t.Fatalf("Download: %v", err)
	}
	entry, err := dst.InfoByName("MAIN.gear")
	if err != nil {
		t.Fatalf("InfoByName: %v", err)
	}
	entries, err := ads.ParseSymbolEntries(entry)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].Type != "E_Gear" {
		t.Errorf("downloaded entries = %+v, want type E_Gear", entries)
	}
}
