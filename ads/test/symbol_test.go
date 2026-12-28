package ads_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// symEntryEqual compares two symbol entries for equality.
// SymbolEntry holds a slice, so == no longer works.
func symEntryEqual(a, b ads.SymbolEntry) bool {
	return a.IGroup == b.IGroup && a.IOffset == b.IOffset &&
		a.Size == b.Size && a.DataType == b.DataType && a.Flags == b.Flags &&
		a.Name == b.Name && a.Type == b.Type && a.Comment == b.Comment &&
		slices.Equal(a.Attributes, b.Attributes)
}

// buildSymbolEntry hand-builds a symbol entry blob.
func buildSymbolEntry(name, typ, comment string, iGroup, iOffset, size, dataType uint32) []byte {
	var b []byte
	u32 := func(v uint32) {
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], v)
		b = append(b, buf[:]...)
	}
	u16 := func(v uint16) {
		var buf [2]byte
		binary.LittleEndian.PutUint16(buf[:], v)
		b = append(b, buf[:]...)
	}
	u32(uint32(30 + len(name) + 1 + len(typ) + 1 + len(comment) + 1)) // entryLength
	u32(iGroup)
	u32(iOffset)
	u32(size)
	u32(dataType)
	u32(0) // flags
	u16(uint16(len(name)))
	u16(uint16(len(typ)))
	u16(uint16(len(comment)))
	b = append(b, name...)
	b = append(b, 0)
	b = append(b, typ...)
	b = append(b, 0)
	b = append(b, comment...)
	b = append(b, 0)
	return b
}

func TestParseSymbolEntriesSingle(t *testing.T) {
	blob := buildSymbolEntry("nCounter", "DINT", "the counter", 0xF002, 0x1000, 4, ads.DTDInt)

	entries, err := ads.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	e := entries[0]
	if e.Name != "nCounter" || e.Type != "DINT" || e.Comment != "the counter" {
		t.Errorf("strings = %q/%q/%q", e.Name, e.Type, e.Comment)
	}
	if e.IGroup != 0xF002 || e.IOffset != 0x1000 || e.Size != 4 || e.DataType != ads.DTDInt {
		t.Errorf("header fields = %+v", e)
	}
	if int(e.EntryLength) != len(blob) {
		t.Errorf("EntryLength = %d, want %d", e.EntryLength, len(blob))
	}
}

func TestParseSymbolEntriesMultiple(t *testing.T) {
	blob := append(
		buildSymbolEntry("a", "BOOL", "", 0xF002, 1, 1, ads.DTBool),
		buildSymbolEntry("b", "REAL", "float value", 0xF002, 5, 4, ads.DTReal)...,
	)

	entries, err := ads.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	if entries[0].Name != "a" || entries[0].DataType != ads.DTBool {
		t.Errorf("entry 0 = %+v", entries[0])
	}
	if entries[0].Comment != "" {
		t.Errorf("entry 0 comment = %q, want empty", entries[0].Comment)
	}
	if entries[1].Name != "b" || entries[1].Comment != "float value" {
		t.Errorf("entry 1 = %+v", entries[1])
	}
}

func TestParseSymbolEntriesEmptyBlob(t *testing.T) {
	entries, err := ads.ParseSymbolEntries(nil)
	if err != nil {
		t.Fatalf("ads.ParseSymbolEntries(nil): %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("got %d entries, want 0", len(entries))
	}
}

func TestParseSymbolEntriesTruncated(t *testing.T) {
	blob := buildSymbolEntry("n", "DINT", "c", 0xF002, 0, 4, ads.DTDInt)
	for n := 1; n < len(blob); n++ {
		if _, err := ads.ParseSymbolEntries(blob[:n]); err == nil {
			t.Errorf("truncated at %d bytes: want error", n)
		}
	}
}

func TestParseSymbolEntriesCorruptLengths(t *testing.T) {
	tests := []struct {
		name   string
		mutate func([]byte)
	}{
		{"entryLength too small", func(b []byte) {
			binary.LittleEndian.PutUint32(b[0:4], 10)
		}},
		{"entryLength too large", func(b []byte) {
			binary.LittleEndian.PutUint32(b[0:4], 0xFFFF)
		}},
		{"nameLength too large", func(b []byte) {
			binary.LittleEndian.PutUint16(b[24:26], 0xFF)
		}},
		{"typeLength too large", func(b []byte) {
			binary.LittleEndian.PutUint16(b[26:28], 0xFF)
		}},
		{"commentLength too large", func(b []byte) {
			binary.LittleEndian.PutUint16(b[28:30], 0xFF)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			blob := buildSymbolEntry("n", "DINT", "c", 0xF002, 0, 4, ads.DTDInt)
			tt.mutate(blob)
			if _, err := ads.ParseSymbolEntries(blob); err == nil {
				t.Errorf("want error")
			}
		})
	}
}

func TestParseSymbolEntriesEmbeddedNUL(t *testing.T) {
	// Length-delimited strings may contain NULs.
	blob := buildSymbolEntry("weird\x00name", "T", "c", 0xF002, 0, 1, ads.DTByte)
	entries, err := ads.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if entries[0].Name != "weird\x00name" {
		t.Errorf("Name = %q", entries[0].Name)
	}
}

func TestEncodeSymbolEntryGolden(t *testing.T) {
	// ads.EncodeSymbolEntry matches the hand-built blob.
	e := ads.SymbolEntry{
		IGroup:   0xF002,
		IOffset:  0x1000,
		Size:     4,
		DataType: ads.DTDInt,
		Flags:    ads.SymFlagReadOnly,
		Name:     "nCounter",
		Type:     "DINT",
		Comment:  "the counter",
	}
	// The encoder computes EntryLength from the blob.
	e.EntryLength = 999 // garbage input: the encoder ignores it
	got := ads.EncodeSymbolEntry(e)
	e.EntryLength = 0
	want := buildSymbolEntry("nCounter", "DINT", "the counter", 0xF002, 0x1000, 4, ads.DTDInt)
	// Builder hardcodes flags=0; patch to cover Flags.
	binary.LittleEndian.PutUint32(want[20:24], ads.SymFlagReadOnly)
	if !bytes.Equal(got, want) {
		t.Errorf("ads.EncodeSymbolEntry = %x,\nwant %x", got, want)
	}
	if n := binary.LittleEndian.Uint32(got[0:4]); int(n) != len(got) {
		t.Errorf("EntryLength field = %d, want %d", n, len(got))
	}
	parsed, err := ads.ParseSymbolEntries(got)
	if err != nil || len(parsed) != 1 {
		t.Fatalf("ads.ParseSymbolEntries(ads.EncodeSymbolEntry(e)): %d entries, %v", len(parsed), err)
	}
	e.EntryLength = uint32(len(got))
	if !symEntryEqual(parsed[0], e) {
		t.Errorf("round-trip mismatch:\n got %+v\nwant %+v", parsed[0], e)
	}
}

func TestEncodeSymbolEntriesRoundTrip(t *testing.T) {
	entries := []ads.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 1, Size: 4, DataType: ads.DTDInt, Name: "MAIN.a", Type: "DINT"},
		{IGroup: ads.IGrpSymValByHnd, IOffset: 2, Size: 1, DataType: ads.DTBool, Name: "MAIN.b", Type: "BOOL", Comment: "flag"},
		{IGroup: ads.IGrpSymValByHnd, IOffset: 3, Size: 2, DataType: ads.DTWord, Name: "MAIN.c", Type: "WORD", Flags: ads.SymFlagReadOnly},
	}
	blob := ads.EncodeSymbolEntries(entries)

	parsed, err := ads.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(parsed) != len(entries) {
		t.Fatalf("got %d entries, want %d", len(parsed), len(entries))
	}
	// EntryLength chains: lengths sum to the blob.
	off := 0
	for i, e := range entries {
		enc := ads.EncodeSymbolEntry(e)
		if int(parsed[i].EntryLength) != len(enc) {
			t.Errorf("entry %d EntryLength = %d, want %d", i, parsed[i].EntryLength, len(enc))
		}
		off += int(parsed[i].EntryLength)
		// All fields but EntryLength round-trip.
		got, want := parsed[i], e
		got.EntryLength, want.EntryLength = 0, 0
		if !symEntryEqual(got, want) {
			t.Errorf("entry %d:\n got %+v\nwant %+v", i, got, want)
		}
	}
	if off != len(blob) {
		t.Errorf("EntryLength chain sums to %d, blob is %d", off, len(blob))
	}

	// An empty blob encodes and parses to nothing.
	if len(ads.EncodeSymbolEntries(nil)) != 0 {
		t.Error("ads.EncodeSymbolEntries(nil) should be empty")
	}
}

func TestEncodeDecodeValueRoundTrip(t *testing.T) {
	tests := []struct {
		dataType uint32
		value    any
		size     int
	}{
		{ads.DTBool, true, 1},
		{ads.DTBool, false, 1},
		{ads.DTInt, int16(-1234), 2},
		{ads.DTDInt, int32(-123456), 4},
		{ads.DTReal, float32(3.5), 4},
		{ads.DTLReal, float64(3.14159265358979), 8},
		{ads.DTSInt, int8(-123), 1},
		{ads.DTByte, uint8(0xAB), 1},
		{ads.DTWord, uint16(0xBEEF), 2},
		{ads.DTDWord, uint32(0xDEADBEEF), 4},
		{ads.DTLInt, int64(-1234567890123), 8},
		{ads.DTLWord, uint64(0x123456789ABCDEF0), 8},
	}
	for _, tt := range tests {
		enc, err := ads.EncodeValue(tt.dataType, tt.value)
		if err != nil {
			t.Fatalf("ads.EncodeValue(0x%X, %v): %v", tt.dataType, tt.value, err)
		}
		if len(enc) != tt.size {
			t.Errorf("ads.EncodeValue(0x%X) = %d bytes, want %d", tt.dataType, len(enc), tt.size)
		}
		dec, err := ads.DecodeValue(tt.dataType, enc)
		if err != nil {
			t.Fatalf("ads.DecodeValue(0x%X): %v", tt.dataType, err)
		}
		if dec != tt.value {
			t.Errorf("round trip 0x%X: got %#v, want %#v", tt.dataType, dec, tt.value)
		}
	}
}

func TestEncodeValueGolden(t *testing.T) {
	enc, err := ads.EncodeValue(ads.DTDWord, uint32(0x12345678))
	if err != nil {
		t.Fatalf("EncodeValue: %v", err)
	}
	want := []byte{0x78, 0x56, 0x34, 0x12}
	if string(enc) != string(want) {
		t.Errorf("ads.EncodeValue = %x, want %x", enc, want)
	}

	enc, err = ads.EncodeValue(ads.DTBool, true)
	if err != nil {
		t.Fatalf("EncodeValue: %v", err)
	}
	if enc[0] != 1 {
		t.Errorf("ads.EncodeValue(true) = %x", enc)
	}
}

func TestEncodeValueTypeMismatch(t *testing.T) {
	if _, err := ads.EncodeValue(ads.DTInt, int32(1)); err == nil {
		t.Errorf("ads.EncodeValue(ads.DTInt, int32): want error")
	}
	if _, err := ads.EncodeValue(ads.DTBigType, "not bytes"); err == nil {
		t.Errorf("ads.EncodeValue(ads.DTBigType, string): want error")
	}
	if _, err := ads.EncodeValue(0x99, uint32(1)); err == nil {
		t.Errorf("ads.EncodeValue(unsupported): want error")
	}
}

// TestBigTypeCodec: BIGTYPE is a raw LE memory image.
func TestBigTypeCodec(t *testing.T) {
	src := []byte{0x01, 0x02, 0xFF, 0x80}

	enc, err := ads.EncodeValue(ads.DTBigType, src)
	if err != nil {
		t.Fatalf("EncodeValue: %v", err)
	}
	if !bytes.Equal(enc, src) {
		t.Errorf("ads.EncodeValue = %x, want %x", enc, src)
	}
	// The encoded buffer is a copy of the source.
	src[0] = 0xEE
	if enc[0] != 0x01 {
		t.Errorf("ads.EncodeValue aliases the input: %x", enc)
	}

	dec, err := ads.DecodeValue(ads.DTBigType, enc)
	if err != nil {
		t.Fatalf("DecodeValue: %v", err)
	}
	b, ok := dec.([]byte)
	if !ok {
		t.Fatalf("ads.DecodeValue = %T, want []byte", dec)
	}
	if !bytes.Equal(b, []byte{0x01, 0x02, 0xFF, 0x80}) {
		t.Errorf("ads.DecodeValue = %x", b)
	}
	// The decoded value is a fresh copy.
	enc[0] = 0xEE
	if b[0] != 0x01 {
		t.Errorf("ads.DecodeValue aliases the input: %x", b)
	}

	// Empty images round-trip (zero-sized struct).
	enc, err = ads.EncodeValue(ads.DTBigType, []byte{})
	if err != nil || len(enc) != 0 {
		t.Errorf("ads.EncodeValue(empty) = %x, %v; want empty, nil", enc, err)
	}
	dec, err = ads.DecodeValue(ads.DTBigType, nil)
	if err != nil {
		t.Fatalf("ads.DecodeValue(nil): %v", err)
	}
	if b, ok := dec.([]byte); !ok || len(b) != 0 {
		t.Errorf("ads.DecodeValue(nil) = %#v, want empty []byte", dec)
	}
}

// TestEncodeValueIntAcceptance: Go ints accepted.
func TestEncodeValueIntAcceptance(t *testing.T) {
	tests := []struct {
		dataType uint32
		value    any
		native   any
		size     int
	}{
		{ads.DTInt, int(-1234), int16(-1234), 2},
		{ads.DTDInt, int(-123456), int32(-123456), 4},
		{ads.DTSInt, int(-123), int8(-123), 1},
		{ads.DTByte, int(0xAB), uint8(0xAB), 1},
		{ads.DTWord, int(0xBEEF), uint16(0xBEEF), 2},
		{ads.DTDWord, int(0xDEADBEEF), uint32(0xDEADBEEF), 4},
		{ads.DTLInt, int(-1234567890123), int64(-1234567890123), 8},
		{ads.DTLWord, int(0x123456789ABCDEF0), uint64(0x123456789ABCDEF0), 8},
	}
	for _, tt := range tests {
		encInt, err := ads.EncodeValue(tt.dataType, tt.value)
		if err != nil {
			t.Fatalf("ads.EncodeValue(0x%X, int): %v", tt.dataType, err)
		}
		encNative, err := ads.EncodeValue(tt.dataType, tt.native)
		if err != nil {
			t.Fatalf("ads.EncodeValue(0x%X, native): %v", tt.dataType, err)
		}
		if !bytes.Equal(encInt, encNative) {
			t.Errorf("ads.EncodeValue(0x%X): int %x != native %x", tt.dataType, encInt, encNative)
		}
		if len(encInt) != tt.size {
			t.Errorf("ads.EncodeValue(0x%X) = %d bytes, want %d", tt.dataType, len(encInt), tt.size)
		}
	}
}

// TestEncodeValueIntOutOfRange: bad ints rejected.
func TestEncodeValueIntOutOfRange(t *testing.T) {
	overInt32 := int(math.MaxInt32) + 1 // only meaningful where int > 32 bits
	tests := []struct {
		dataType uint32
		value    any
	}{
		{ads.DTInt, int(math.MaxInt16 + 1)},
		{ads.DTInt, int(math.MinInt16 - 1)},
		{ads.DTDInt, overInt32},
		{ads.DTSInt, int(math.MaxInt8 + 1)},
		{ads.DTSInt, int(math.MinInt8 - 1)},
		{ads.DTByte, int(-1)},
		{ads.DTByte, int(math.MaxUint8 + 1)},
		{ads.DTWord, int(-1)},
		{ads.DTWord, int(math.MaxUint16 + 1)},
		{ads.DTDWord, int(-1)},
		{ads.DTLWord, int(-1)},
	}
	for _, tt := range tests {
		if _, err := ads.EncodeValue(tt.dataType, tt.value); err == nil {
			t.Errorf("ads.EncodeValue(0x%X, %#v): want error", tt.dataType, tt.value)
		}
	}
}

func TestDecodeValueErrors(t *testing.T) {
	if _, err := ads.DecodeValue(ads.DTDInt, []byte{1, 2, 3}); err == nil {
		t.Errorf("ads.DecodeValue short buffer: want error")
	}
	if _, err := ads.DecodeValue(0x99, []byte{1, 2, 3, 4}); err == nil {
		t.Errorf("ads.DecodeValue unsupported type: want error")
	}
	// ads.DecodeValue tolerates extra trailing bytes.
	v, err := ads.DecodeValue(ads.DTWord, []byte{1, 2, 99})
	if err != nil {
		t.Fatalf("DecodeValue: %v", err)
	}
	if v != uint16(0x0201) {
		t.Errorf("ads.DecodeValue = %#v", v)
	}
}

func TestDataTypeName(t *testing.T) {
	for _, tc := range []struct {
		dt   uint32
		want string
	}{
		{ads.DTVoid, "VOID"},
		{ads.DTInt, "INT"},
		{ads.DTDInt, "DINT"},
		{ads.DTReal, "REAL"},
		{ads.DTLReal, "LREAL"},
		{ads.DTSInt, "SINT"},
		{ads.DTByte, "BYTE"},
		{ads.DTWord, "WORD"},
		{ads.DTDWord, "DWORD"},
		{ads.DTLInt, "LINT"},
		{ads.DTLWord, "LWORD"},
		{ads.DTString, "STRING"},
		{ads.DTWString, "WSTRING"},
		{ads.DTBool, "BOOL"},
		{ads.DTBigType, "BIGTYPE"},
		{0xFF, "0xFF"},
	} {
		if got := ads.DataTypeName(tc.dt); got != tc.want {
			t.Errorf("ads.DataTypeName(0x%02X) = %q, want %q", tc.dt, got, tc.want)
		}
	}
}

// TestStringDecodeValue: PLC buffers decode to Go.
func TestStringDecodeValue(t *testing.T) {
	for _, tc := range []struct {
		dataType uint32
		buf      []byte
		want     string
	}{
		{ads.DTString, []byte{'h', 'i', 0, 0}, "hi"},
		{ads.DTString, []byte{'a', 'b', 'c'}, "abc"}, // unterminated
		{ads.DTWString, []byte{'h', 0, 'i', 0, 0, 0}, "hi"},
	} {
		got, err := ads.DecodeValue(tc.dataType, tc.buf)
		if err != nil {
			t.Fatalf("ads.DecodeValue(0x%X, %v): %v", tc.dataType, tc.buf, err)
		}
		if got != tc.want {
			t.Errorf("ads.DecodeValue(0x%X, %v) = %q, want %q", tc.dataType, tc.buf, got, tc.want)
		}
	}
	if _, err := ads.DecodeValue(ads.DTString, nil); err == nil {
		t.Errorf("ads.DecodeValue(ads.DTString, nil): want error")
	}
	if _, err := ads.DecodeValue(ads.DTWString, []byte{1}); err == nil {
		t.Errorf("ads.DecodeValue(ads.DTWString, odd): want error")
	}
}

// ads.EncodeValue refuses strings without a size.
func TestEncodeValueStringNeedsSize(t *testing.T) {
	for _, dt := range []uint32{ads.DTString, ads.DTWString} {
		_, err := ads.EncodeValue(dt, "hello")
		if err == nil {
			t.Fatalf("ads.EncodeValue(0x%X, %q): want error", dt, "hello")
		}
		if !strings.Contains(err.Error(), "ads.EncodePlcString") {
			t.Errorf("ads.EncodeValue(0x%X) error = %q, want pointer to ads.EncodePlcString", dt, err)
		}
	}
}

// symAttrBlobOpts shapes a hand-built symbol entry blob
// with optional trailing sections (C# AdsSymbolEntry).
type symAttrBlobOpts struct {
	flags    uint32
	guid     []byte                  // 16 bytes with SymFlagTypeGuid
	attrs    []ads.DataTypeAttribute // attribute section
	extFlags uint32                  // u32 with SymFlagExtendedFlags
	trailing []byte                  // ignored tail (refactor/pad)
}

// buildSymAttrBlob hand-builds a symbol entry blob:
// header, three strings, then the flag-gated sections.
func buildSymAttrBlob(name, typ, comment string, o symAttrBlobOpts) []byte {
	var b []byte
	u32 := func(v uint32) {
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], v)
		b = append(b, buf[:]...)
	}
	u16 := func(v uint16) {
		var buf [2]byte
		binary.LittleEndian.PutUint16(buf[:], v)
		b = append(b, buf[:]...)
	}
	body := len(name) + 1 + len(typ) + 1 + len(comment) + 1
	if o.flags&ads.SymFlagTypeGuid != 0 {
		body += len(o.guid)
	}
	if o.flags&ads.SymFlagAttributes != 0 {
		body += 2
		for _, a := range o.attrs {
			body += 2 + len(a.Name) + 1 + len(a.Value) + 1
		}
	}
	if o.flags&ads.SymFlagExtendedFlags != 0 {
		body += 4
	}
	body += len(o.trailing)
	u32(uint32(30 + body)) // entryLength
	u32(0xF002)            // iGroup
	u32(0)                 // iOffset
	u32(4)                 // size
	u32(ads.DTDInt)        // dataType
	u32(o.flags)
	u16(uint16(len(name)))
	u16(uint16(len(typ)))
	u16(uint16(len(comment)))
	b = append(b, name...)
	b = append(b, 0)
	b = append(b, typ...)
	b = append(b, 0)
	b = append(b, comment...)
	b = append(b, 0)
	b = append(b, o.guid...)
	if o.flags&ads.SymFlagAttributes != 0 {
		u16(uint16(len(o.attrs)))
		for _, a := range o.attrs {
			b = append(b, byte(len(a.Name)), byte(len(a.Value)))
			b = append(b, a.Name...)
			b = append(b, 0)
			b = append(b, a.Value...)
			b = append(b, 0)
		}
	}
	if o.flags&ads.SymFlagExtendedFlags != 0 {
		u32(o.extFlags)
	}
	b = append(b, o.trailing...)
	return b
}

func TestParseSymbolEntriesAttributes(t *testing.T) {
	// Golden wire format: the attribute section is a u16
	// count, then per attribute two u8 lengths and the
	// name/value NUL strings (AdsAttributeEntry.Marshal).
	blob := buildSymAttrBlob("LREAL_CONST.NAN", "LREAL", "", symAttrBlobOpts{
		flags: ads.SymFlagAttributes,
		attrs: []ads.DataTypeAttribute{{Name: "const_runtime_replaced"}},
	})
	e := mustParseOne(t, blob)[0]
	if len(e.Attributes) != 1 {
		t.Fatalf("got %d attributes, want 1", len(e.Attributes))
	}
	if e.Attributes[0].Name != "const_runtime_replaced" || e.Attributes[0].Value != "" {
		t.Errorf("attr 0 = %+v", e.Attributes[0])
	}
	// The encoder must reproduce this exact blob.
	enc := ads.SymbolEntry{
		IGroup:     0xF002,
		Size:       4,
		DataType:   ads.DTDInt,
		Name:       "LREAL_CONST.NAN",
		Type:       "LREAL",
		Attributes: []ads.DataTypeAttribute{{Name: "const_runtime_replaced"}},
	}
	if got := ads.EncodeSymbolEntry(enc); !bytes.Equal(got, blob) {
		t.Errorf("encoder output mismatches hand-built blob:\n got %x\nwant %x", got, blob)
	}
}

// mustParseOne parses a one-entry blob or fails the test.
func mustParseOne(t *testing.T, blob []byte) []ads.SymbolEntry {
	t.Helper()
	entries, err := ads.ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	return entries
}

func TestSymbolEntryAttributesRoundTrip(t *testing.T) {
	e := ads.SymbolEntry{
		IGroup:   ads.IGrpSymValByHnd,
		IOffset:  7,
		Size:     1,
		DataType: ads.DTBool,
		Name:     "MAIN.b",
		Type:     "BOOL",
		Comment:  "a flag",
		Attributes: []ads.DataTypeAttribute{
			{Name: "TcContextName", Value: "PlcTask"},
			{Name: "const_runtime_replaced"},
			{Name: "OPC.UA.DA", Value: "1"},
		},
	}
	blob := ads.EncodeSymbolEntries([]ads.SymbolEntry{e})
	got, want := mustParseOne(t, blob)[0], e
	got.EntryLength, want.EntryLength = 0, 0
	// The encoder sets SymFlagAttributes automatically.
	want.Flags |= ads.SymFlagAttributes
	if !symEntryEqual(got, want) {
		t.Errorf("round-trip mismatch:\n got %+v\nwant %+v", got, want)
	}
	if got.Flags&ads.SymFlagAttributes == 0 {
		t.Errorf("encoder did not set SymFlagAttributes: flags = 0x%X", got.Flags)
	}
}

func TestParseSymbolEntriesGUIDBeforeAttributes(t *testing.T) {
	// The 16-byte type GUID section precedes the
	// attribute section; the parser must skip it.
	guid := make([]byte, 16)
	for i := range guid {
		guid[i] = byte(i + 1)
	}
	blob := buildSymAttrBlob("MAIN.s", "STRING", "", symAttrBlobOpts{
		flags: ads.SymFlagTypeGuid | ads.SymFlagAttributes,
		guid:  guid,
		attrs: []ads.DataTypeAttribute{{Name: "a", Value: "b"}},
	})
	entries := mustParseOne(t, blob)
	if len(entries[0].Attributes) != 1 ||
		entries[0].Attributes[0].Name != "a" || entries[0].Attributes[0].Value != "b" {
		t.Errorf("attr = %+v, want [{a b}]", entries[0].Attributes)
	}
}

func TestParseSymbolEntriesExtendedFlagsAfterAttributes(t *testing.T) {
	// After the attribute section an extended-flags u32
	// and ignored trailing bytes may follow.
	blob := buildSymAttrBlob("MAIN.x", "DINT", "", symAttrBlobOpts{
		flags:    ads.SymFlagAttributes | ads.SymFlagExtendedFlags,
		attrs:    []ads.DataTypeAttribute{{Name: "k", Value: "v"}},
		extFlags: 0x101,
		trailing: []byte{9, 9, 9},
	})
	entries := mustParseOne(t, blob)
	if len(entries[0].Attributes) != 1 || entries[0].Attributes[0].Name != "k" {
		t.Errorf("attr = %+v", entries[0].Attributes)
	}
	if int(entries[0].EntryLength) != len(blob) {
		t.Errorf("EntryLength = %d, want %d", entries[0].EntryLength, len(blob))
	}
}

func TestParseSymbolEntriesAttributeCorrupt(t *testing.T) {
	base := buildSymAttrBlob("n", "T", "", symAttrBlobOpts{
		flags: ads.SymFlagAttributes,
		attrs: []ads.DataTypeAttribute{{Name: "abc", Value: "xyz"}},
	})
	// Layout: header(30) + "n\0"(2) + "T\0"(2) + "\0"(1)
	// + count(2) + nlen(1) + vlen(1) + "abc" + NUL + ...
	nameNUL := 30 + 2 + 2 + 1 + 2 + 2 + 3 // NUL after "abc"
	countOff := 30 + 2 + 2 + 1
	tests := []struct {
		name   string
		mutate func([]byte)
	}{
		{"attribute name NUL corrupted", func(b []byte) { b[nameNUL] = 'X' }},
		{"attribute count too large", func(b []byte) {
			binary.LittleEndian.PutUint16(b[countOff:], 0xFFFF)
		}},
		{"attribute value NUL corrupted", func(b []byte) { b[nameNUL+1+3] = 'X' }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			blob := append([]byte(nil), base...)
			tt.mutate(blob)
			if _, err := ads.ParseSymbolEntries(blob); err == nil {
				t.Errorf("want error")
			}
		})
	}
	// Every truncation of a valid attribute blob errors.
	for n := 30; n < len(base); n++ {
		if _, err := ads.ParseSymbolEntries(base[:n]); err == nil {
			t.Errorf("truncated at %d bytes: want error", n)
		}
	}
}
