package ads_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

func TestStructFieldSize(t *testing.T) {
	fixed := []struct {
		f    ads.StructField
		size int
	}{
		{ads.StructField{Name: "b", DataType: ads.DTBool}, 1},
		{ads.StructField{Name: "si", DataType: ads.DTSInt}, 1},
		{ads.StructField{Name: "by", DataType: ads.DTByte}, 1},
		{ads.StructField{Name: "i", DataType: ads.DTInt}, 2},
		{ads.StructField{Name: "w", DataType: ads.DTWord}, 2},
		{ads.StructField{Name: "d", DataType: ads.DTDInt}, 4},
		{ads.StructField{Name: "dw", DataType: ads.DTDWord}, 4},
		{ads.StructField{Name: "r", DataType: ads.DTReal}, 4},
		{ads.StructField{Name: "l", DataType: ads.DTLInt}, 8},
		{ads.StructField{Name: "lw", DataType: ads.DTLWord}, 8},
		{ads.StructField{Name: "lr", DataType: ads.DTLReal}, 8},
	}
	for _, c := range fixed {
		n, ok := ads.StructFieldSize(c.f)
		if !ok || n != c.size {
			t.Errorf("ads.StructFieldSize(%s) = (%d, %v), want (%d, true)", c.f.Name, n, ok, c.size)
		}
	}
	// STRING/WSTRING take the declared buffer size.
	if n, ok := ads.StructFieldSize(ads.StructField{DataType: ads.DTString, Size: 6}); !ok || n != 6 {
		t.Errorf("ads.StructFieldSize(STRING 6) = (%d, %v), want (6, true)", n, ok)
	}
	if n, ok := ads.StructFieldSize(ads.StructField{DataType: ads.DTWString, Size: 8}); !ok || n != 8 {
		t.Errorf("ads.StructFieldSize(WSTRING 8) = (%d, %v), want (8, true)", n, ok)
	}
	// Invalid sizes and non-fixed types are rejected.
	for _, f := range []ads.StructField{
		{DataType: ads.DTString, Size: 0},
		{DataType: ads.DTWString, Size: 1}, // odd
		{DataType: ads.DTWString, Size: 0}, // too small
		{DataType: ads.DTBigType, Size: 4}, // nested composite
		{DataType: ads.DTVoid},             // no encoding
		{DataType: 0x77},                   // unknown
	} {
		if n, ok := ads.StructFieldSize(f); ok {
			t.Errorf("ads.StructFieldSize(%+v) = (%d, true), want false", f, n)
		}
	}
}

func TestEncodeStructValuePacked(t *testing.T) {
	// Mixed struct: DINT id, BOOL flag, STRING, REAL.
	fields := []ads.StructField{
		{Name: "id", DataType: ads.DTDInt},
		{Name: "flag", DataType: ads.DTBool},
		{Name: "name", DataType: ads.DTString, Size: 6},
		{Name: "value", DataType: ads.DTReal},
	}
	values := []any{int32(7), true, "hi", float32(1.5)}
	got, err := ads.EncodeStructValue(fields, values)
	if err != nil {
		t.Fatalf("EncodeStructValue: %v", err)
	}
	// Packed LE: 7 | 1 | "hi\0\0\0\0" | 1.5.
	want := []byte{
		7, 0, 0, 0, // DINT 7
		1,                    // BOOL true
		'h', 'i', 0, 0, 0, 0, // STRING(5) "hi" + NUL + padding
		0x00, 0x00, 0xC0, 0x3F, // REAL 1.5
	}
	if !bytes.Equal(got, want) {
		t.Errorf("ads.EncodeStructValue = %x, want %x", got, want)
	}

	// Decode is the exact inverse.
	dec, err := ads.DecodeStructValue(fields, got)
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
		fields []ads.StructField
		values []any
	}{
		{
			"empty struct",
			nil, nil,
		},
		{
			"single DINT",
			[]ads.StructField{{Name: "n", DataType: ads.DTDInt}},
			[]any{int32(-42)},
		},
		{
			"WSTRING field",
			[]ads.StructField{{Name: "w", DataType: ads.DTWString, Size: 8}},
			[]any{"ho"},
		},
		{
			"all fixed types",
			[]ads.StructField{
				{Name: "a", DataType: ads.DTBool},
				{Name: "b", DataType: ads.DTSInt},
				{Name: "c", DataType: ads.DTInt},
				{Name: "d", DataType: ads.DTDInt},
				{Name: "e", DataType: ads.DTReal},
				{Name: "f", DataType: ads.DTLReal},
				{Name: "g", DataType: ads.DTWord},
				{Name: "h", DataType: ads.DTDWord},
			},
			[]any{false, int8(-1), int16(300), int32(1 << 20), float32(2.5), float64(-3.5), uint16(7), uint32(9)},
		},
	}
	for _, c := range cases {
		enc, err := ads.EncodeStructValue(c.fields, c.values)
		if err != nil {
			t.Errorf("%s: EncodeStructValue: %v", c.name, err)
			continue
		}
		dec, err := ads.DecodeStructValue(c.fields, enc)
		if err != nil {
			t.Errorf("%s: DecodeStructValue: %v", c.name, err)
			continue
		}
		if len(dec) != len(c.values) {
			t.Errorf("%s: decoded %d values, want %d", c.name, len(dec), len(c.values))
			continue
		}
		// Re-encode to compare: avoids float equality.
		re, err := ads.EncodeStructValue(c.fields, dec)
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
	dint := ads.StructField{Name: "n", DataType: ads.DTDInt}
	cases := []struct {
		name   string
		fields []ads.StructField
		values []any
	}{
		{"field/value count mismatch", []ads.StructField{dint}, []any{int32(1), int32(2)}},
		{"bigtype field", []ads.StructField{{Name: "x", DataType: ads.DTBigType, Size: 4}}, []any{[]byte{1, 2, 3, 4}}},
		{"void field", []ads.StructField{{Name: "x", DataType: ads.DTVoid}}, []any{nil}},
		{"unknown field", []ads.StructField{{Name: "x", DataType: 0x77}}, []any{1}},
		{"wrong go type", []ads.StructField{dint}, []any{"not int32"}},
		{"string overflow", []ads.StructField{{Name: "s", DataType: ads.DTString, Size: 2}}, []any{"toolong"}},
	}
	for _, c := range cases {
		if _, err := ads.EncodeStructValue(c.fields, c.values); err == nil {
			t.Errorf("%s: EncodeStructValue: want error", c.name)
		}
	}
	// The field name shows up in the error for a bad value.
	_, err := ads.EncodeStructValue([]ads.StructField{{Name: "count", DataType: ads.DTDInt}}, []any{"bad"})
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "count") {
		t.Errorf("error = %q, want the field name", err)
	}
}

func TestDecodeStructValueErrors(t *testing.T) {
	fields := []ads.StructField{
		{Name: "n", DataType: ads.DTDInt},
		{Name: "s", DataType: ads.DTString, Size: 4},
	}
	// A truncated image fails.
	if _, err := ads.DecodeStructValue(fields, []byte{1, 0, 0, 0, 'a'}); err == nil {
		t.Errorf("ads.DecodeStructValue truncated: want error")
	}
	// An oversized image fails.
	if _, err := ads.DecodeStructValue(fields, []byte{1, 0, 0, 0, 'a', 0, 0, 0, 9}); err == nil {
		t.Errorf("ads.DecodeStructValue oversized: want error")
	}
	// A field with no fixed wire size fails.
	if _, err := ads.DecodeStructValue([]ads.StructField{{Name: "x", DataType: ads.DTBigType, Size: 4}}, []byte{1, 2, 3, 4}); err == nil {
		t.Errorf("ads.DecodeStructValue bigtype field: want error")
	}
}
