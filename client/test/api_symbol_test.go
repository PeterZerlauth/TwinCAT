package client_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// --- symbol listing

func TestListSymbolsAPI(t *testing.T) {
	blob := append(symEntryBlob("MAIN.a", "DINT", 1, 4, symbol.DINT),
		symEntryBlob("MAIN.b", "BOOL", 2, 1, symbol.BOOL)...)

	var handleHits int32
	var infoHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymUploadInfo:
			info := make([]byte, 8)
			binary.LittleEndian.PutUint32(info[0:4], 2) // count
			binary.LittleEndian.PutUint32(info[4:8], uint32(len(blob)))
			return &fakeResp{payload: readDataPayload(info)}
		case ads.IGrpSymUpload:
			return &fakeResp{payload: readDataPayload(blob)}
		case ads.IGrpSymHndByName:
			atomic.AddInt32(&handleHits, 1)
			return &fakeResp{payload: readDataPayload(u32LE(1))}
		case ads.IGrpSymInfoByNameEx:
			atomic.AddInt32(&infoHits, 1)
			return &fakeResp{payload: readDataPayload(symEntryBlob("MAIN.a", "DINT", 1, 4, symbol.DINT))}
		}
		return nil
	})

	entries, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("ListSymbols = %d entries, want 2", len(entries))
	}
	if entries[0].Name != "MAIN.a" || entries[0].Type != "DINT" ||
		entries[0].IOffset != 1 || entries[0].Size != 4 || entries[0].DataType != symbol.DINT {
		t.Errorf("entry 0 = %+v", entries[0])
	}
	if entries[1].Name != "MAIN.b" || entries[1].IOffset != 2 || entries[1].Size != 1 {
		t.Errorf("entry 1 = %+v", entries[1])
	}

	// The listing populates the name cache: ReadSymbol
	// is served from it without a 0xF009 on the wire.
	if sym, err := c.ReadSymbol("MAIN.a"); err != nil || sym.Name != "MAIN.a" {
		t.Fatalf("cached ReadSymbol = %+v, %v", sym, err)
	}
	if atomic.LoadInt32(&infoHits) != 0 {
		t.Errorf("ListSymbols did not populate the name cache (%d info wire hits)", infoHits)
	}

	// Handles always resolve via 0xF003: the upload's
	// IOffset is a process-image address on TC3, not a
	// handle, so the listing must not cache it as one.
	if h, err := c.CreateHandle("MAIN.a"); err != nil || h != 1 {
		t.Fatalf("CreateHandle after listing = %d, %v", h, err)
	}
	if atomic.LoadInt32(&handleHits) != 1 {
		t.Errorf("CreateHandle after listing hit the wire %d times, want 1", handleHits)
	}
	if h, err := c.CreateHandle("MAIN.a"); err != nil || h != 1 {
		t.Fatalf("cached CreateHandle = %d, %v", h, err)
	}
	if atomic.LoadInt32(&handleHits) != 1 {
		t.Errorf("cached CreateHandle hit the wire (%d hits)", handleHits)
	}

	// Empty table: blobSize 0 short-circuits to nil, nil.
	empty := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymUploadInfo {
			return nil
		}
		info := make([]byte, 8) // count 0, blobSize 0
		return &fakeResp{payload: readDataPayload(info)}
	})
	got, err := empty.ListSymbols()
	if err != nil || got != nil {
		t.Errorf("ListSymbols empty = %v, %v; want nil, nil", got, err)
	}

	// Error result and short info payload.
	badInfo := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymUploadInfo {
			return nil
		}
		return &fakeResp{payload: readErrPayload(ads.ErrDeviceError.Code)}
	})
	if _, err := badInfo.ListSymbols(); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("ListSymbols error = %v, want ErrDeviceError", err)
	}

	shortInfo := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymUploadInfo {
			return nil
		}
		return &fakeResp{payload: readDataPayload([]byte{1, 2, 3})} // < 8 bytes
	})
	if _, err := shortInfo.ListSymbols(); err == nil {
		t.Fatal("ListSymbols short info should fail")
	}
}

// TestListSymbolsAttributes checks that PLC attributes
// survive the 0xF00C upload parse and the name cache.
func TestListSymbolsAttributes(t *testing.T) {
	attrs := []symbol.DataTypeAttribute{{Name: "TcContextName", Value: "PlcTask"}}
	withAttr := symbol.SymbolEntry{
		IGroup: ads.IGrpSymValByHnd, IOffset: 3, Size: 1,
		DataType: symbol.BOOL, Name: "MAIN.flag", Type: "BOOL",
		Attributes: attrs,
	}
	plain := symbol.SymbolEntry{
		IGroup: ads.IGrpSymValByHnd, IOffset: 4, Size: 4,
		DataType: symbol.DINT, Name: "MAIN.n", Type: "DINT",
	}
	blob := symbol.EncodeSymbolEntries([]symbol.SymbolEntry{withAttr, plain})

	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymUploadInfo:
			info := make([]byte, 8)
			binary.LittleEndian.PutUint32(info[0:4], 2)
			binary.LittleEndian.PutUint32(info[4:8], uint32(len(blob)))
			return &fakeResp{payload: readDataPayload(info)}
		case ads.IGrpSymUpload:
			return &fakeResp{payload: readDataPayload(blob)}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(symbol.EncodeSymbolEntry(withAttr))}
		}
		return nil
	})

	entries, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if len(entries[0].Attributes) != 1 || entries[0].Attributes[0] != attrs[0] {
		t.Errorf("entry 0 attributes = %+v, want %+v", entries[0].Attributes, attrs)
	}
	if len(entries[1].Attributes) != 0 {
		t.Errorf("entry 1 should have no attributes: %+v", entries[1])
	}

	// ReadSymbol serves the cached entry, attributes included.
	sym, err := c.ReadSymbol("MAIN.flag")
	if err != nil {
		t.Fatalf("ReadSymbol: %v", err)
	}
	if len(sym.Attributes) != 1 || sym.Attributes[0] != attrs[0] {
		t.Errorf("ReadSymbol attributes = %+v, want %+v", sym.Attributes, attrs)
	}
}

// --- symbol info and typed I/O

func TestReadSymbolAndTypedIO(t *testing.T) {
	blob := symEntryBlob("MAIN.n", "DINT", 2, 4, symbol.DINT)
	value := []byte{42, 0, 0, 0}

	var infoHits, writeHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				atomic.AddInt32(&infoHits, 1)
				return &fakeResp{payload: readDataPayload(blob)}
			case ads.IGrpSymValByHnd:
				return &fakeResp{payload: readDataPayload(value)}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 2 {
				t.Errorf("write = group %#x offset %d, want 0xF005 offset 2", group, offset)
				return &fakeResp{payload: writeErrPayload(ads.ErrDeviceError.Code)}
			}
			atomic.AddInt32(&writeHits, 1)
			if len(data) != 4 || binary.LittleEndian.Uint32(data) != 9 {
				t.Errorf("write data = %v, want int32(9)", data)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	entry, err := c.ReadSymbol("MAIN.n")
	if err != nil {
		t.Fatalf("ReadSymbol: %v", err)
	}
	if entry.Name != "MAIN.n" || entry.Type != "DINT" || entry.IOffset != 2 ||
		entry.Size != 4 || entry.DataType != symbol.DINT {
		t.Errorf("ReadSymbol = %+v", entry)
	}
	if atomic.LoadInt32(&infoHits) != 1 {
		t.Errorf("ReadSymbol wire hits = %d, want 1", infoHits)
	}

	// Read uses the cached info.
	v, err := c.ReadAny("MAIN.n")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read = %#v, want int32(42)", v)
	}
	if atomic.LoadInt32(&infoHits) != 1 {
		t.Errorf("Read refetched info (hits = %d)", infoHits)
	}

	// Write encodes int32(9) and writes by handle.
	if err := c.WriteAny("MAIN.n", int32(9)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Errorf("Write wire hits = %d, want 1", writeHits)
	}

	// A wrong Go type fails before the wire.
	if err := c.WriteAny("MAIN.n", "not an int"); err == nil {
		t.Error("Write with a string for DINT should fail")
	}

	// Empty name fails before any wire traffic.
	if _, err := c.ReadSymbol(""); err == nil {
		t.Error("ReadSymbol(\"\") should fail")
	}

	// Empty info blob: "no symbol info" error.
	emptyInfo := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(1))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(nil)}
		}
		return nil
	})
	if _, err := emptyInfo.ReadSymbol("MAIN.x"); err == nil {
		t.Error("ReadSymbol with an empty blob should fail")
	}
}

// --- data type discovery

func TestDataTypeAPI(t *testing.T) {
	// DataTypes reports sorted, deduplicated codes.
	blob := append(symEntryBlob("MAIN.a", "DINT", 1, 4, symbol.DINT),
		append(symEntryBlob("MAIN.b", "STRING", 2, 7, symbol.STRING),
			symEntryBlob("MAIN.c", "DINT", 3, 4, symbol.DINT)...)...)

	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymUploadInfo:
			info := make([]byte, 8)
			binary.LittleEndian.PutUint32(info[0:4], 3) // count
			binary.LittleEndian.PutUint32(info[4:8], uint32(len(blob)))
			return &fakeResp{payload: readDataPayload(info)}
		case ads.IGrpSymUpload:
			return &fakeResp{payload: readDataPayload(blob)}
		}
		return nil
	})

	got, err := c.DataTypes()
	if err != nil {
		t.Fatalf("DataTypes: %v", err)
	}
	if len(got) != 2 || got[0] != symbol.DINT || got[1] != symbol.STRING {
		t.Errorf("DataTypes = %#x, want [DINT STRING]", got)
	}

	// Empty table: no symbols, no types.
	empty := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymUploadInfo {
			return nil
		}
		return &fakeResp{payload: readDataPayload(make([]byte, 8))} // count 0
	})
	types, err := empty.DataTypes()
	if err != nil || len(types) != 0 {
		t.Errorf("DataTypes empty = %v, %v; want [], nil", types, err)
	}

	// Wire error propagates.
	bad := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymUploadInfo {
			return nil
		}
		return &fakeResp{payload: readErrPayload(ads.ErrDeviceError.Code)}
	})
	if _, err := bad.DataTypes(); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("DataTypes error = %v, want ErrDeviceError", err)
	}
}

// --- PLC string typed I/O

func TestStringTypedIO(t *testing.T) {
	greeting := []byte("hello\x00\x00") // "hello" + NUL + padding
	name := []byte{0x68, 0x00, 0x69, 0x00, 0x00, 0x00}
	greetingEntry := symEntryBlob("MAIN.greeting", "STRING", 1, 7, symbol.STRING)
	nameEntry := symEntryBlob("MAIN.name", "WSTRING", 2, 6, symbol.WSTRING)

	var writeHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, tail := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				// 0xF003 lookups carry the name NUL-terminated.
				if string(tail) == "MAIN.name\x00" {
					return &fakeResp{payload: readDataPayload(u32LE(2))}
				}
				return &fakeResp{payload: readDataPayload(u32LE(1))}
			case ads.IGrpSymInfoByNameEx:
				// The server answers with the one entry for the name.
				if string(tail) == "MAIN.name\x00" {
					return &fakeResp{payload: readDataPayload(nameEntry)}
				}
				return &fakeResp{payload: readDataPayload(greetingEntry)}
			case ads.IGrpSymValByHnd:
				_, offset, _, _ := parseReadReq(t, payload)
				if offset == 2 { // handle 2 → WSTRING value
					return &fakeResp{payload: readDataPayload(name)}
				}
				return &fakeResp{payload: readDataPayload(greeting)}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd {
				t.Errorf("write = group %#x, want 0xF005", group)
				return &fakeResp{payload: writeErrPayload(ads.ErrDeviceError.Code)}
			}
			atomic.AddInt32(&writeHits, 1)
			switch offset {
			case 1: // STRING buffer: "bye" + NUL + padding = 7 bytes
				if len(data) != 7 || string(data[:3]) != "bye" || data[3] != 0 {
					t.Errorf("STRING write data = %v, want \"bye\"+NUL+pad (7 bytes)", data)
				}
			case 2: // WSTRING buffer: "hi" UTF-16LE + NUL word = 6 bytes
				want := []byte{0x68, 0x00, 0x69, 0x00, 0x00, 0x00}
				if len(data) != 6 || !bytes.Equal(data, want) {
					t.Errorf("WSTRING write data = %v, want %v", data, want)
				}
			default:
				t.Errorf("write offset = %d, want handle 1 or 2", offset)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	// Read decodes the NUL-terminated buffers to Go strings.
	v, err := c.ReadAny("MAIN.greeting")
	if err != nil {
		t.Fatalf("Read STRING: %v", err)
	}
	if s, ok := v.(string); !ok || s != "hello" {
		t.Errorf("Read STRING = %#v, want \"hello\"", v)
	}
	v, err = c.ReadAny("MAIN.name")
	if err != nil {
		t.Fatalf("Read WSTRING: %v", err)
	}
	if s, ok := v.(string); !ok || s != "hi" {
		t.Errorf("Read WSTRING = %#v, want \"hi\"", v)
	}

	// Write encodes into the fixed buffer.
	if err := c.WriteAny("MAIN.greeting", "bye"); err != nil {
		t.Fatalf("Write STRING: %v", err)
	}
	if err := c.WriteAny("MAIN.name", "hi"); err != nil {
		t.Fatalf("Write WSTRING: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 2 {
		t.Errorf("Write wire hits = %d, want 2", writeHits)
	}

	// Over-long text fails before the wire.
	if err := c.WriteAny("MAIN.greeting", "toolong!"); err == nil {
		t.Error("Write of an over-long STRING should fail")
	}
	// A wrong Go type fails before the wire.
	if err := c.WriteAny("MAIN.name", int32(1)); err == nil {
		t.Error("Write of an int to a WSTRING should fail")
	}
	if atomic.LoadInt32(&writeHits) != 2 {
		t.Errorf("failed writes hit the wire (hits = %d, want 2)", writeHits)
	}
}

// TestBigTypeTypedIO drives BIGTYPE Read/Write.
// Reads return raw images; writes pass []byte.
func TestBigTypeTypedIO(t *testing.T) {
	value := []byte{0x01, 0x02, 0x03, 0x04}
	entry := symEntryBlob("MAIN.pt", "BIGTYPE", 1, 4, symbol.BIGTYPE)

	var writeHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(1))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(entry)}
			case ads.IGrpSymValByHnd:
				return &fakeResp{payload: readDataPayload(value)}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd {
				t.Errorf("write = group %#x, want 0xF005", group)
				return &fakeResp{payload: writeErrPayload(ads.ErrDeviceError.Code)}
			}
			atomic.AddInt32(&writeHits, 1)
			if offset != 1 {
				t.Errorf("write offset = %d, want handle 1", offset)
			}
			if !bytes.Equal(data, []byte{5, 6, 7, 8}) {
				t.Errorf("BIGTYPE write data = %x, want 05060708", data)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	// Read decodes to the raw memory image.
	v, err := c.ReadAny("MAIN.pt")
	if err != nil {
		t.Fatalf("Read BIGTYPE: %v", err)
	}
	b, ok := v.([]byte)
	if !ok {
		t.Fatalf("Read BIGTYPE = %T, want []byte", v)
	}
	if !bytes.Equal(b, value) {
		t.Errorf("Read BIGTYPE = %x, want %x", b, value)
	}

	// Write passes the raw image through, exact size.
	if err := c.WriteAny("MAIN.pt", []byte{5, 6, 7, 8}); err != nil {
		t.Fatalf("Write BIGTYPE: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Errorf("Write wire hits = %d, want 1", writeHits)
	}

	// Wrong length or type fails before the wire.
	if err := c.WriteAny("MAIN.pt", []byte{1, 2}); err == nil {
		t.Error("Write of a short BIGTYPE image should fail")
	}
	if err := c.WriteAny("MAIN.pt", int32(1)); err == nil {
		t.Error("Write of an int to a BIGTYPE should fail")
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Errorf("failed writes hit the wire (hits = %d, want 1)", writeHits)
	}
}

// --- symbol download

func TestDownloadSymbolsAPI(t *testing.T) {
	entries := []symbol.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 1, Size: 4, DataType: symbol.DINT, Name: "MAIN.a", Type: "DINT"},
		{IGroup: ads.IGrpSymValByHnd, IOffset: 2, Size: 1, DataType: symbol.BOOL, Name: "MAIN.b", Type: "BOOL", Flags: symbol.SymFlagReadOnly},
	}
	blob := symbol.EncodeSymbolEntries(entries)

	// The blob rides to IGrpSymDownload at offset 0.
	// A success clears the symbol caches.
	var hits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdWrite:
			group, offset, size, data := parseReadReq(t, payload)
			if group != ads.IGrpSymDownload || offset != 0 ||
				size != uint32(len(blob)) || !bytes.Equal(data, blob) {
				t.Errorf("download request = group %#x offset %d size %d, data %v",
					group, offset, size, data)
			}
			return &fakeResp{payload: okResult4()}
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSymHndByName {
				atomic.AddInt32(&hits, 1)
				return &fakeResp{payload: readDataPayload(u32LE(1))}
			}
		}
		return nil
	})
	if _, err := c.CreateHandle("MAIN.a"); err != nil {
		t.Fatalf("CreateHandle: %v", err)
	}
	if err := c.DownloadSymbols(entries); err != nil {
		t.Fatalf("DownloadSymbols: %v", err)
	}
	if _, err := c.CreateHandle("MAIN.a"); err != nil {
		t.Fatalf("CreateHandle after download: %v", err)
	}
	if atomic.LoadInt32(&hits) != 2 {
		t.Errorf("handle lookups on the wire = %d, want 2 (download cleared the cache)", hits)
	}

	// An empty download still clears the caches.
	empty := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			group, _, size, data := parseReadReq(t, payload)
			if group != ads.IGrpSymDownload || size != 0 || len(data) != 0 {
				t.Errorf("empty download = group %#x size %d data %v", group, size, data)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	if err := empty.DownloadSymbols(nil); err != nil {
		t.Fatalf("DownloadSymbols(nil): %v", err)
	}

	// Error results propagate.
	c2 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			return &fakeResp{payload: writeErrPayload(ads.ErrDeviceError.Code)}
		}
		return nil
	})
	if err := c2.DownloadSymbols(entries); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("DownloadSymbols error = %v, want ErrDeviceError", err)
	}
}

// --- read by name

func TestReadByNameAPI(t *testing.T) {
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, tail := parseReadReq(t, payload)
		if group != ads.IGrpSymValByName {
			return nil
		}
		if string(tail) != "MAIN.n\x00" {
			t.Errorf("read-by-name payload carries %q, want MAIN.n+NUL", tail)
		}
		return &fakeResp{payload: readDataPayload([]byte{42, 0, 0, 0})}
	})
	data, err := c.ReadByName("MAIN.n", 4)
	if err != nil {
		t.Fatalf("ReadByName: %v", err)
	}
	if len(data) != 4 || data[0] != 42 {
		t.Errorf("ReadByName = %v, want 42 LE", data)
	}

	if _, err := c.ReadByName("", 4); err == nil {
		t.Error(`ReadByName("") should fail`)
	}

	// Not-found result.
	nf := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymValByName {
			return nil
		}
		return &fakeResp{payload: readErrPayload(ads.ErrSymbolNotFound.Code)}
	})
	if _, err := nf.ReadByName("MAIN.x", 4); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadByName unknown = %v, want ErrSymbolNotFound", err)
	}

	// Response longer than requested: ErrInvalidSize.
	big := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymValByName {
			return nil
		}
		return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4, 5})} // size asked: 4
	})
	if _, err := big.ReadByName("MAIN.n", 4); !errors.Is(err, ads.ErrInvalidSize) {
		t.Errorf("ReadByName oversized = %v, want ErrInvalidSize", err)
	}
}
