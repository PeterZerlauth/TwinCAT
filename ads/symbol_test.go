package ads

import (
	"encoding/binary"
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
		{DTByte, uint8(0xAB), 1},
		{DTWord, uint16(0xBEEF), 2},
		{DTDWord, uint32(0xDEADBEEF), 4},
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
	if _, err := EncodeValue(0x99, uint32(1)); err == nil {
		t.Errorf("EncodeValue(unsupported): want error")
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
