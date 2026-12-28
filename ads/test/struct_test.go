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

func TestStructImageSize(t *testing.T) {
	cases := []struct {
		name    string
		fields  []ads.StructField
		packed  int
		aligned int
	}{
		{
			"empty",
			nil, 0, 0,
		},
		{
			// The shape of the PLC's MAIN.stTest.
			"PLC stTest shape",
			[]ads.StructField{
				{Name: "c", DataType: ads.DTDInt},
				{Name: "f", DataType: ads.DTBool},
				{Name: "s", DataType: ads.DTReal},
			},
			9, 12,
		},
		{
			"string field",
			[]ads.StructField{
				{Name: "id", DataType: ads.DTDInt},
				{Name: "flag", DataType: ads.DTBool},
				{Name: "name", DataType: ads.DTString, Size: 6},
				{Name: "value", DataType: ads.DTReal},
			},
			15, 16,
		},
		{
			"trailing pad to max alignment",
			[]ads.StructField{
				{Name: "d", DataType: ads.DTDInt},
				{Name: "i", DataType: ads.DTInt},
			},
			6, 8,
		},
		{
			"8-byte member alignment",
			[]ads.StructField{
				{Name: "l", DataType: ads.DTLReal},
				{Name: "b", DataType: ads.DTBool},
			},
			9, 16,
		},
		{
			"no padding needed",
			[]ads.StructField{
				{Name: "a", DataType: ads.DTInt},
				{Name: "b", DataType: ads.DTInt},
			},
			4, 4,
		},
	}
	for _, c := range cases {
		n, err := ads.StructImageSize(ads.LayoutPacked, c.fields)
		if err != nil || n != c.packed {
			t.Errorf("%s: packed size = (%d, %v), want %d", c.name, n, err, c.packed)
		}
		n, err = ads.StructImageSize(ads.LayoutAligned, c.fields)
		if err != nil || n != c.aligned {
			t.Errorf("%s: aligned size = (%d, %v), want %d", c.name, n, err, c.aligned)
		}
	}
	// Fields without a fixed size fail under both layouts.
	bad := []ads.StructField{{Name: "x", DataType: ads.DTBigType, Size: 4}}
	for _, layout := range []ads.StructLayout{ads.LayoutPacked, ads.LayoutAligned} {
		if _, err := ads.StructImageSize(layout, bad); err == nil {
			t.Errorf("StructImageSize(%s) with a BIGTYPE field: want error", layout)
		}
	}
}

// mixedFields declares the mixed encode/decode struct:
// DINT id, BOOL flag, STRING, REAL.
var mixedFields = []ads.StructField{
	{Name: "id", DataType: ads.DTDInt},
	{Name: "flag", DataType: ads.DTBool},
	{Name: "name", DataType: ads.DTString, Size: 6},
	{Name: "value", DataType: ads.DTReal},
}

var mixedValues = []any{int32(7), true, "hi", float32(1.5)}

func TestEncodeStructValuePacked(t *testing.T) {
	got, err := ads.EncodeStructValue(ads.LayoutPacked, mixedFields, mixedValues)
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
	dec, err := ads.DecodeStructValue(ads.LayoutPacked, mixedFields, got)
	if err != nil {
		t.Fatalf("DecodeStructValue: %v", err)
	}
	if len(dec) != 4 || dec[0] != int32(7) || dec[1] != true || dec[2] != "hi" || dec[3] != float32(1.5) {
		t.Errorf("round-trip = %v, want [7 true hi 1.5]", dec)
	}
}

func TestEncodeStructValueAligned(t *testing.T) {
	got, err := ads.EncodeStructValue(ads.LayoutAligned, mixedFields, mixedValues)
	if err != nil {
		t.Fatalf("EncodeStructValue: %v", err)
	}
	// TC3 default layout: DINT@0, BOOL@4, STRING@5,
	// pad@11, REAL@12 — 16 bytes.
	want := []byte{
		7, 0, 0, 0, // DINT 7 @0
		1,                    // BOOL true @4
		'h', 'i', 0, 0, 0, 0, // STRING(6) "hi" @5
		0,                      // padding @11
		0x00, 0x00, 0xC0, 0x3F, // REAL 1.5 @12
	}
	if !bytes.Equal(got, want) {
		t.Errorf("ads.EncodeStructValue = %x, want %x", got, want)
	}

	dec, err := ads.DecodeStructValue(ads.LayoutAligned, mixedFields, got)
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
		for _, layout := range []ads.StructLayout{ads.LayoutPacked, ads.LayoutAligned} {
			enc, err := ads.EncodeStructValue(layout, c.fields, c.values)
			if err != nil {
				t.Errorf("%s/%s: EncodeStructValue: %v", c.name, layout, err)
				continue
			}
			dec, err := ads.DecodeStructValue(layout, c.fields, enc)
			if err != nil {
				t.Errorf("%s/%s: DecodeStructValue: %v", c.name, layout, err)
				continue
			}
			if len(dec) != len(c.values) {
				t.Errorf("%s/%s: decoded %d values, want %d", c.name, layout, len(dec), len(c.values))
				continue
			}
			// Re-encode to compare: avoids float equality.
			re, err := ads.EncodeStructValue(layout, c.fields, dec)
			if err != nil {
				t.Errorf("%s/%s: re-encode: %v", c.name, layout, err)
				continue
			}
			if !bytes.Equal(re, enc) {
				t.Errorf("%s/%s: round-trip changed bytes: %x != %x", c.name, layout, re, enc)
			}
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
		if _, err := ads.EncodeStructValue(ads.LayoutPacked, c.fields, c.values); err == nil {
			t.Errorf("%s: EncodeStructValue: want error", c.name)
		}
	}
	// The field name shows up in the error for a bad value.
	_, err := ads.EncodeStructValue(ads.LayoutPacked,
		[]ads.StructField{{Name: "count", DataType: ads.DTDInt}}, []any{"bad"})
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
	if _, err := ads.DecodeStructValue(ads.LayoutPacked, fields, []byte{1, 0, 0, 0, 'a'}); err == nil {
		t.Errorf("ads.DecodeStructValue truncated: want error")
	}
	// A field with no fixed wire size fails.
	if _, err := ads.DecodeStructValue(ads.LayoutAligned,
		[]ads.StructField{{Name: "x", DataType: ads.DTBigType, Size: 4}}, []byte{1, 2, 3, 4}); err == nil {
		t.Errorf("ads.DecodeStructValue bigtype field: want error")
	}
	// Trailing padding is tolerated: {DINT, INT} aligned is
	// 8 bytes; the fields end at 6 and the last 2 are pad.
	padded := []byte{1, 0, 0, 0, 2, 0, 0, 0}
	dec, err := ads.DecodeStructValue(ads.LayoutAligned,
		[]ads.StructField{
			{Name: "n", DataType: ads.DTDInt},
			{Name: "i", DataType: ads.DTInt},
		}, padded)
	if err != nil {
		t.Fatalf("DecodeStructValue with trailing pad: %v", err)
	}
	if len(dec) != 2 || dec[0] != int32(1) || dec[1] != int16(2) {
		t.Errorf("decoded = %v, want [1 2]", dec)
	}
}
