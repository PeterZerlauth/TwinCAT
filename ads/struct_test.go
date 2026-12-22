package ads

import (
	"bytes"
	"testing"
)

func TestStructFieldSize(t *testing.T) {
	fixed := []struct {
		f    StructField
		size int
	}{
		{StructField{Name: "b", DataType: DTBool}, 1},
		{StructField{Name: "si", DataType: DTSInt}, 1},
		{StructField{Name: "by", DataType: DTByte}, 1},
		{StructField{Name: "i", DataType: DTInt}, 2},
		{StructField{Name: "w", DataType: DTWord}, 2},
		{StructField{Name: "d", DataType: DTDInt}, 4},
		{StructField{Name: "dw", DataType: DTDWord}, 4},
		{StructField{Name: "r", DataType: DTReal}, 4},
		{StructField{Name: "l", DataType: DTLInt}, 8},
		{StructField{Name: "lw", DataType: DTLWord}, 8},
		{StructField{Name: "lr", DataType: DTLReal}, 8},
	}
	for _, c := range fixed {
		n, ok := StructFieldSize(c.f)
		if !ok || n != c.size {
			t.Errorf("StructFieldSize(%s) = (%d, %v), want (%d, true)", c.f.Name, n, ok, c.size)
		}
	}
	// STRING/WSTRING take the declared buffer size.
	if n, ok := StructFieldSize(StructField{DataType: DTString, Size: 6}); !ok || n != 6 {
		t.Errorf("StructFieldSize(STRING 6) = (%d, %v), want (6, true)", n, ok)
	}
	if n, ok := StructFieldSize(StructField{DataType: DTWString, Size: 8}); !ok || n != 8 {
		t.Errorf("StructFieldSize(WSTRING 8) = (%d, %v), want (8, true)", n, ok)
	}
	// Invalid string buffer sizes and non-fixed types are rejected.
	for _, f := range []StructField{
		{DataType: DTString, Size: 0},
		{DataType: DTWString, Size: 1}, // odd
		{DataType: DTWString, Size: 0}, // too small
		{DataType: DTBigType, Size: 4}, // nested composite
		{DataType: DTVoid},             // no encoding
		{DataType: 0x77},               // unknown
	} {
		if n, ok := StructFieldSize(f); ok {
			t.Errorf("StructFieldSize(%+v) = (%d, true), want false", f, n)
		}
	}
}

func TestEncodeStructValuePacked(t *testing.T) {
	// A mixed struct: DINT id, BOOL flag, STRING(5) name, REAL value.
	fields := []StructField{
		{Name: "id", DataType: DTDInt},
		{Name: "flag", DataType: DTBool},
		{Name: "name", DataType: DTString, Size: 6},
		{Name: "value", DataType: DTReal},
	}
	values := []any{int32(7), true, "hi", float32(1.5)}
	got, err := EncodeStructValue(fields, values)
	if err != nil {
		t.Fatalf("EncodeStructValue: %v", err)
	}
	// Packed little-endian: 7 (4) | 1 (1) | "hi\0\0\0\0" (6) | 1.5 (4).
	want := []byte{
		7, 0, 0, 0, // DINT 7
		1,                    // BOOL true
		'h', 'i', 0, 0, 0, 0, // STRING(5) "hi" + NUL + padding
		0x00, 0x00, 0xC0, 0x3F, // REAL 1.5
	}
	if !bytes.Equal(got, want) {
		t.Errorf("EncodeStructValue = %x, want %x", got, want)
	}

	// Decode is the exact inverse.
	dec, err := DecodeStructValue(fields, got)
	if err != nil {
		t.Fatalf("DecodeStructValue: %v", err)
	}
	if len(dec) != 4 || dec[0] != int32(7) || dec[1] != true || dec[2] != "hi" || dec[3] != float32(1.5) {
		t.Errorf("round-trip = %v, want [7 true hi 1.5]", dec)
	}
}

func TestStructRoundTrips(t *testing.T) {
	cases := []struct {
		name   string
		fields []StructField
		values []any
	}{
		{
			"empty struct",
			nil, nil,
		},
		{
			"single DINT",
			[]StructField{{Name: "n", DataType: DTDInt}},
			[]any{int32(-42)},
		},
		{
			"WSTRING field",
			[]StructField{{Name: "w", DataType: DTWString, Size: 8}},
			[]any{"ho"},
		},
		{
			"all fixed types",
			[]StructField{
				{Name: "a", DataType: DTBool},
				{Name: "b", DataType: DTSInt},
				{Name: "c", DataType: DTInt},
				{Name: "d", DataType: DTDInt},
				{Name: "e", DataType: DTReal},
				{Name: "f", DataType: DTLReal},
				{Name: "g", DataType: DTWord},
				{Name: "h", DataType: DTDWord},
			},
			[]any{false, int8(-1), int16(300), int32(1 << 20), float32(2.5), float64(-3.5), uint16(7), uint32(9)},
		},
	}
	for _, c := range cases {
		enc, err := EncodeStructValue(c.fields, c.values)
		if err != nil {
			t.Errorf("%s: EncodeStructValue: %v", c.name, err)
			continue
		}
		dec, err := DecodeStructValue(c.fields, enc)
		if err != nil {
			t.Errorf("%s: DecodeStructValue: %v", c.name, err)
			continue
		}
		if len(dec) != len(c.values) {
			t.Errorf("%s: decoded %d values, want %d", c.name, len(dec), len(c.values))
			continue
		}
		// Re-encode and compare bytes: exact for all types, and avoids
		// float equality on the decoded values.
		re, err := EncodeStructValue(c.fields, dec)
		if err != nil {
			t.Errorf("%s: re-encode: %v", c.name, err)
			continue
		}
		if !bytes.Equal(re, enc) {
			t.Errorf("%s: round-trip changed bytes: %x != %x", c.name, re, enc)
		}
	}
}

func TestEncodeStructValueErrors(t *testing.T) {
	dint := StructField{Name: "n", DataType: DTDInt}
	cases := []struct {
		name   string
		fields []StructField
		values []any
	}{
		{"field/value count mismatch", []StructField{dint}, []any{int32(1), int32(2)}},
		{"bigtype field", []StructField{{Name: "x", DataType: DTBigType, Size: 4}}, []any{[]byte{1, 2, 3, 4}}},
		{"void field", []StructField{{Name: "x", DataType: DTVoid}}, []any{nil}},
		{"unknown field", []StructField{{Name: "x", DataType: 0x77}}, []any{1}},
		{"wrong go type", []StructField{dint}, []any{"not int32"}},
		{"string overflow", []StructField{{Name: "s", DataType: DTString, Size: 2}}, []any{"toolong"}},
	}
	for _, c := range cases {
		if _, err := EncodeStructValue(c.fields, c.values); err == nil {
			t.Errorf("%s: EncodeStructValue: want error", c.name)
		}
	}
	// The field name shows up in the error for a bad value.
	_, err := EncodeStructValue([]StructField{{Name: "count", DataType: DTDInt}}, []any{"bad"})
	if err == nil {
		t.Fatal("want error")
	}
	if !bytes.Contains([]byte(err.Error()), []byte("count")) {
		t.Errorf("error = %q, want the field name", err)
	}
}

func TestDecodeStructValueErrors(t *testing.T) {
	fields := []StructField{
		{Name: "n", DataType: DTDInt},
		{Name: "s", DataType: DTString, Size: 4},
	}
	// A truncated image (missing part of the STRING field) fails.
	if _, err := DecodeStructValue(fields, []byte{1, 0, 0, 0, 'a'}); err == nil {
		t.Errorf("DecodeStructValue truncated: want error")
	}
	// An oversized image (trailing bytes beyond the layout) fails.
	if _, err := DecodeStructValue(fields, []byte{1, 0, 0, 0, 'a', 0, 0, 0, 9}); err == nil {
		t.Errorf("DecodeStructValue oversized: want error")
	}
	// A field with no fixed wire size fails.
	if _, err := DecodeStructValue([]StructField{{Name: "x", DataType: DTBigType, Size: 4}}, []byte{1, 2, 3, 4}); err == nil {
		t.Errorf("DecodeStructValue bigtype field: want error")
	}
}
