package ads

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

// buildSymbolEntry hand-builds one symbol entry blob: 30-byte header plus
// NUL-terminated name, type and comment strings.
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
	blob := buildSymbolEntry("nCounter", "DINT", "the counter", 0xF002, 0x1000, 4, DTDInt)

	entries, err := ParseSymbolEntries(blob)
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
	if e.IGroup != 0xF002 || e.IOffset != 0x1000 || e.Size != 4 || e.DataType != DTDInt {
		t.Errorf("header fields = %+v", e)
	}
	if int(e.EntryLength) != len(blob) {
		t.Errorf("EntryLength = %d, want %d", e.EntryLength, len(blob))
	}
}

func TestParseSymbolEntriesMultiple(t *testing.T) {
	blob := append(
		buildSymbolEntry("a", "BOOL", "", 0xF002, 1, 1, DTBool),
		buildSymbolEntry("b", "REAL", "float value", 0xF002, 5, 4, DTReal)...,
	)

	entries, err := ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	if entries[0].Name != "a" || entries[0].DataType != DTBool {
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
	entries, err := ParseSymbolEntries(nil)
	if err != nil {
		t.Fatalf("ParseSymbolEntries(nil): %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("got %d entries, want 0", len(entries))
	}
}

func TestParseSymbolEntriesTruncated(t *testing.T) {
	blob := buildSymbolEntry("n", "DINT", "c", 0xF002, 0, 4, DTDInt)
	for n := 1; n < len(blob); n++ {
		if _, err := ParseSymbolEntries(blob[:n]); err == nil {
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
			blob := buildSymbolEntry("n", "DINT", "c", 0xF002, 0, 4, DTDInt)
			tt.mutate(blob)
			if _, err := ParseSymbolEntries(blob); err == nil {
				t.Errorf("want error")
			}
		})
	}
}

func TestParseSymbolEntriesEmbeddedNUL(t *testing.T) {
	// Length-delimited strings may contain NUL bytes; they are preserved.
	blob := buildSymbolEntry("weird\x00name", "T", "c", 0xF002, 0, 1, DTByte)
	entries, err := ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if entries[0].Name != "weird\x00name" {
		t.Errorf("Name = %q", entries[0].Name)
	}
}

func TestEncodeSymbolEntryGolden(t *testing.T) {
	// EncodeSymbolEntry must produce the same bytes the hand-built
	// builder (and the server's upload blob) produce for the same fields.
	e := SymbolEntry{
		IGroup:   0xF002,
		IOffset:  0x1000,
		Size:     4,
		DataType: DTDInt,
		Flags:    SymFlagReadOnly,
		Name:     "nCounter",
		Type:     "DINT",
		Comment:  "the counter",
	}
	// The input's EntryLength is zero; the encoder must compute it and
	// the blob must chain itself (EntryLength field == blob size).
	e.EntryLength = 999 // garbage input: the encoder ignores it
	got := EncodeSymbolEntry(e)
	e.EntryLength = 0
	want := buildSymbolEntry("nCounter", "DINT", "the counter", 0xF002, 0x1000, 4, DTDInt)
	// The builder hardcodes flags=0; patch it so the comparison covers Flags.
	binary.LittleEndian.PutUint32(want[20:24], SymFlagReadOnly)
	if !bytes.Equal(got, want) {
		t.Errorf("EncodeSymbolEntry = %x,\nwant %x", got, want)
	}
	if n := binary.LittleEndian.Uint32(got[0:4]); int(n) != len(got) {
		t.Errorf("EntryLength field = %d, want %d", n, len(got))
	}
	parsed, err := ParseSymbolEntries(got)
	if err != nil || len(parsed) != 1 {
		t.Fatalf("ParseSymbolEntries(EncodeSymbolEntry(e)): %d entries, %v", len(parsed), err)
	}
	e.EntryLength = uint32(len(got))
	if parsed[0] != e {
		t.Errorf("round-trip mismatch:\n got %+v\nwant %+v", parsed[0], e)
	}
}

func TestEncodeSymbolEntriesRoundTrip(t *testing.T) {
	entries := []SymbolEntry{
		{IGroup: IGrpSymValByHnd, IOffset: 1, Size: 4, DataType: DTDInt, Name: "MAIN.a", Type: "DINT"},
		{IGroup: IGrpSymValByHnd, IOffset: 2, Size: 1, DataType: DTBool, Name: "MAIN.b", Type: "BOOL", Comment: "flag"},
		{IGroup: IGrpSymValByHnd, IOffset: 3, Size: 2, DataType: DTWord, Name: "MAIN.c", Type: "WORD", Flags: SymFlagReadOnly},
	}
	blob := EncodeSymbolEntries(entries)

	parsed, err := ParseSymbolEntries(blob)
	if err != nil {
		t.Fatalf("ParseSymbolEntries: %v", err)
	}
	if len(parsed) != len(entries) {
		t.Fatalf("got %d entries, want %d", len(parsed), len(entries))
	}
	// EntryLength chains: each entry's declared length matches its slice,
	// and the lengths sum to the blob size.
	off := 0
	for i, e := range entries {
		enc := EncodeSymbolEntry(e)
		if int(parsed[i].EntryLength) != len(enc) {
			t.Errorf("entry %d EntryLength = %d, want %d", i, parsed[i].EntryLength, len(enc))
		}
		off += int(parsed[i].EntryLength)
		// All fields but EntryLength round-trip unchanged (the parser
		// fills EntryLength in from the blob).
		got, want := parsed[i], e
		got.EntryLength, want.EntryLength = 0, 0
		if got != want {
			t.Errorf("entry %d:\n got %+v\nwant %+v", i, got, want)
		}
	}
	if off != len(blob) {
		t.Errorf("EntryLength chain sums to %d, blob is %d", off, len(blob))
	}

	// The empty blob encodes to nothing and parses back to nothing.
	if len(EncodeSymbolEntries(nil)) != 0 {
		t.Error("EncodeSymbolEntries(nil) should be empty")
	}
}

func TestEncodeDecodeValueRoundTrip(t *testing.T) {
	tests := []struct {
		dataType uint32
		value    any
		size     int
	}{
		{DTBool, true, 1},
		{DTBool, false, 1},
		{DTInt, int16(-1234), 2},
		{DTDInt, int32(-123456), 4},
		{DTReal, float32(3.5), 4},
		{DTLReal, float64(3.14159265358979), 8},
		{DTSInt, int8(-123), 1},
		{DTByte, uint8(0xAB), 1},
		{DTWord, uint16(0xBEEF), 2},
		{DTDWord, uint32(0xDEADBEEF), 4},
		{DTLInt, int64(-1234567890123), 8},
		{DTLWord, uint64(0x123456789ABCDEF0), 8},
	}
	for _, tt := range tests {
		enc, err := EncodeValue(tt.dataType, tt.value)
		if err != nil {
			t.Fatalf("EncodeValue(0x%X, %v): %v", tt.dataType, tt.value, err)
		}
		if len(enc) != tt.size {
			t.Errorf("EncodeValue(0x%X) = %d bytes, want %d", tt.dataType, len(enc), tt.size)
		}
		dec, err := DecodeValue(tt.dataType, enc)
		if err != nil {
			t.Fatalf("DecodeValue(0x%X): %v", tt.dataType, err)
		}
		if dec != tt.value {
			t.Errorf("round trip 0x%X: got %#v, want %#v", tt.dataType, dec, tt.value)
		}
	}
}

func TestEncodeValueGolden(t *testing.T) {
	enc, err := EncodeValue(DTDWord, uint32(0x12345678))
	if err != nil {
		t.Fatalf("EncodeValue: %v", err)
	}
	want := []byte{0x78, 0x56, 0x34, 0x12}
	if string(enc) != string(want) {
		t.Errorf("EncodeValue = %x, want %x", enc, want)
	}

	enc, err = EncodeValue(DTBool, true)
	if err != nil {
		t.Fatalf("EncodeValue: %v", err)
	}
	if enc[0] != 1 {
		t.Errorf("EncodeValue(true) = %x", enc)
	}
}

func TestEncodeValueTypeMismatch(t *testing.T) {
	if _, err := EncodeValue(DTInt, int32(1)); err == nil {
		t.Errorf("EncodeValue(DTInt, int32): want error")
	}
	if _, err := EncodeValue(DTBigType, "not bytes"); err == nil {
		t.Errorf("EncodeValue(DTBigType, string): want error")
	}
	if _, err := EncodeValue(0x99, uint32(1)); err == nil {
		t.Errorf("EncodeValue(unsupported): want error")
	}
}

// TestBigTypeCodec pins the BIGTYPE (struct/array/user-defined) value
// encoding: the value IS its raw little-endian memory image, passed through
// as []byte in both directions — with copies at both ends so neither side
// can alias the other's buffer.
func TestBigTypeCodec(t *testing.T) {
	src := []byte{0x01, 0x02, 0xFF, 0x80}

	enc, err := EncodeValue(DTBigType, src)
	if err != nil {
		t.Fatalf("EncodeValue: %v", err)
	}
	if !bytes.Equal(enc, src) {
		t.Errorf("EncodeValue = %x, want %x", enc, src)
	}
	// The encoded buffer is a copy: mutating the source must not touch it.
	src[0] = 0xEE
	if enc[0] != 0x01 {
		t.Errorf("EncodeValue aliases the input: %x", enc)
	}

	dec, err := DecodeValue(DTBigType, enc)
	if err != nil {
		t.Fatalf("DecodeValue: %v", err)
	}
	b, ok := dec.([]byte)
	if !ok {
		t.Fatalf("DecodeValue = %T, want []byte", dec)
	}
	if !bytes.Equal(b, []byte{0x01, 0x02, 0xFF, 0x80}) {
		t.Errorf("DecodeValue = %x", b)
	}
	// The decoded value is a copy: mutating it must not touch the source.
	enc[0] = 0xEE
	if b[0] != 0x01 {
		t.Errorf("DecodeValue aliases the input: %x", b)
	}

	// Empty images round-trip (zero-sized struct).
	enc, err = EncodeValue(DTBigType, []byte{})
	if err != nil || len(enc) != 0 {
		t.Errorf("EncodeValue(empty) = %x, %v; want empty, nil", enc, err)
	}
	dec, err = DecodeValue(DTBigType, nil)
	if err != nil {
		t.Fatalf("DecodeValue(nil): %v", err)
	}
	if b, ok := dec.([]byte); !ok || len(b) != 0 {
		t.Errorf("DecodeValue(nil) = %#v, want empty []byte", dec)
	}
}

// TestEncodeValueIntAcceptance checks the ergonomics relaxation: a plain Go
// int is accepted for every integer ADS type and encodes identically to the
// native wire type.
func TestEncodeValueIntAcceptance(t *testing.T) {
	tests := []struct {
		dataType uint32
		value    any
		native   any
		size     int
	}{
		{DTInt, int(-1234), int16(-1234), 2},
		{DTDInt, int(-123456), int32(-123456), 4},
		{DTSInt, int(-123), int8(-123), 1},
		{DTByte, int(0xAB), uint8(0xAB), 1},
		{DTWord, int(0xBEEF), uint16(0xBEEF), 2},
		{DTDWord, int(0xDEADBEEF), uint32(0xDEADBEEF), 4},
		{DTLInt, int(-1234567890123), int64(-1234567890123), 8},
		{DTLWord, int(0x123456789ABCDEF0), uint64(0x123456789ABCDEF0), 8},
	}
	for _, tt := range tests {
		encInt, err := EncodeValue(tt.dataType, tt.value)
		if err != nil {
			t.Fatalf("EncodeValue(0x%X, int): %v", tt.dataType, err)
		}
		encNative, err := EncodeValue(tt.dataType, tt.native)
		if err != nil {
			t.Fatalf("EncodeValue(0x%X, native): %v", tt.dataType, err)
		}
		if !bytes.Equal(encInt, encNative) {
			t.Errorf("EncodeValue(0x%X): int %x != native %x", tt.dataType, encInt, encNative)
		}
		if len(encInt) != tt.size {
			t.Errorf("EncodeValue(0x%X) = %d bytes, want %d", tt.dataType, len(encInt), tt.size)
		}
	}
}

// TestEncodeValueIntOutOfRange checks that plain ints outside the wire
// width are rejected instead of silently truncated.
func TestEncodeValueIntOutOfRange(t *testing.T) {
	overInt32 := int(math.MaxInt32) + 1 // only meaningful where int > 32 bits
	tests := []struct {
		dataType uint32
		value    any
	}{
		{DTInt, int(math.MaxInt16 + 1)},
		{DTInt, int(math.MinInt16 - 1)},
		{DTDInt, overInt32},
		{DTSInt, int(math.MaxInt8 + 1)},
		{DTSInt, int(math.MinInt8 - 1)},
		{DTByte, int(-1)},
		{DTByte, int(math.MaxUint8 + 1)},
		{DTWord, int(-1)},
		{DTWord, int(math.MaxUint16 + 1)},
		{DTDWord, int(-1)},
		{DTLWord, int(-1)},
	}
	for _, tt := range tests {
		if _, err := EncodeValue(tt.dataType, tt.value); err == nil {
			t.Errorf("EncodeValue(0x%X, %#v): want error", tt.dataType, tt.value)
		}
	}
}

func TestDecodeValueErrors(t *testing.T) {
	if _, err := DecodeValue(DTDInt, []byte{1, 2, 3}); err == nil {
		t.Errorf("DecodeValue short buffer: want error")
	}
	if _, err := DecodeValue(0x99, []byte{1, 2, 3, 4}); err == nil {
		t.Errorf("DecodeValue unsupported type: want error")
	}
	// DecodeValue tolerates extra bytes (reads the first Size bytes).
	v, err := DecodeValue(DTWord, []byte{1, 2, 99})
	if err != nil {
		t.Fatalf("DecodeValue: %v", err)
	}
	if v != uint16(0x0201) {
		t.Errorf("DecodeValue = %#v", v)
	}
}

func TestDataTypeName(t *testing.T) {
	for _, tc := range []struct {
		dt   uint32
		want string
	}{
		{DTVoid, "VOID"},
		{DTInt, "INT"},
		{DTDInt, "DINT"},
		{DTReal, "REAL"},
		{DTLReal, "LREAL"},
		{DTSInt, "SINT"},
		{DTByte, "BYTE"},
		{DTWord, "WORD"},
		{DTDWord, "DWORD"},
		{DTLInt, "LINT"},
		{DTLWord, "LWORD"},
		{DTString, "STRING"},
		{DTWString, "WSTRING"},
		{DTBool, "BOOL"},
		{DTBigType, "BIGTYPE"},
		{0xFF, "0xFF"},
	} {
		if got := DataTypeName(tc.dt); got != tc.want {
			t.Errorf("DataTypeName(0x%02X) = %q, want %q", tc.dt, got, tc.want)
		}
	}
}

// TestStringDecodeValue checks the DecodeValue string cases: a PLC string
// buffer (however it was produced) decodes to its Go string.
func TestStringDecodeValue(t *testing.T) {
	for _, tc := range []struct {
		dataType uint32
		buf      []byte
		want     string
	}{
		{DTString, []byte{'h', 'i', 0, 0}, "hi"},
		{DTString, []byte{'a', 'b', 'c'}, "abc"}, // unterminated
		{DTWString, []byte{'h', 0, 'i', 0, 0, 0}, "hi"},
	} {
		got, err := DecodeValue(tc.dataType, tc.buf)
		if err != nil {
			t.Fatalf("DecodeValue(0x%X, %v): %v", tc.dataType, tc.buf, err)
		}
		if got != tc.want {
			t.Errorf("DecodeValue(0x%X, %v) = %q, want %q", tc.dataType, tc.buf, got, tc.want)
		}
	}
	if _, err := DecodeValue(DTString, nil); err == nil {
		t.Errorf("DecodeValue(DTString, nil): want error")
	}
	if _, err := DecodeValue(DTWString, []byte{1}); err == nil {
		t.Errorf("DecodeValue(DTWString, odd): want error")
	}
}

// TestEncodeValueStringNeedsSize checks that EncodeValue refuses the
// string types (the buffer size is not derivable from the value) and
// points at the size-aware codecs.
func TestEncodeValueStringNeedsSize(t *testing.T) {
	for _, dt := range []uint32{DTString, DTWString} {
		_, err := EncodeValue(dt, "hello")
		if err == nil {
			t.Fatalf("EncodeValue(0x%X, %q): want error", dt, "hello")
		}
		if !strings.Contains(err.Error(), "EncodePlcString") {
			t.Errorf("EncodeValue(0x%X) error = %q, want pointer to EncodePlcString", dt, err)
		}
	}
}
