package ads_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

func TestStructFieldSize(t *testing.T) {
	fixed := []struct {
		f    ads.StructField
		size int
	}{
		{ads.StructField{Name: "b", DataType: ads.BOOL}, 1},
		{ads.StructField{Name: "si", DataType: ads.SINT}, 1},
		{ads.StructField{Name: "by", DataType: ads.BYTE}, 1},
		{ads.StructField{Name: "i", DataType: ads.INT}, 2},
		{ads.StructField{Name: "w", DataType: ads.WORD}, 2},
		{ads.StructField{Name: "d", DataType: ads.DINT}, 4},
		{ads.StructField{Name: "dw", DataType: ads.DWORD}, 4},
		{ads.StructField{Name: "r", DataType: ads.REAL}, 4},
		{ads.StructField{Name: "l", DataType: ads.LINT}, 8},
		{ads.StructField{Name: "lw", DataType: ads.LWORD}, 8},
		{ads.StructField{Name: "lr", DataType: ads.LREAL}, 8},
	}
	for _, c := range fixed {
		n, ok := ads.StructFieldSize(c.f)
		if !ok || n != c.size {
			t.Errorf("ads.StructFieldSize(%s) = (%d, %v), want (%d, true)", c.f.Name, n, ok, c.size)
		}
	}
	// STRING/WSTRING take the declared buffer size.
	if n, ok := ads.StructFieldSize(ads.StructField{DataType: ads.STRING, Size: 6}); !ok || n != 6 {
		t.Errorf("ads.StructFieldSize(STRING 6) = (%d, %v), want (6, true)", n, ok)
	}
	if n, ok := ads.StructFieldSize(ads.StructField{DataType: ads.WSTRING, Size: 8}); !ok || n != 8 {
		t.Errorf("ads.StructFieldSize(WSTRING 8) = (%d, %v), want (8, true)", n, ok)
	}
	// Invalid sizes and non-fixed types are rejected.
	for _, f := range []ads.StructField{
		{DataType: ads.STRING, Size: 0},
		{DataType: ads.WSTRING, Size: 1}, // odd
		{DataType: ads.WSTRING, Size: 0}, // too small
		{DataType: ads.BIGTYPE, Size: 4}, // nested composite
		{DataType: ads.VOID},             // no encoding
		{DataType: 0x77},                 // unknown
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
				{Name: "c", DataType: ads.DINT},
				{Name: "f", DataType: ads.BOOL},
				{Name: "s", DataType: ads.REAL},
			},
			9, 12,
		},
		{
			"string field",
			[]ads.StructField{
				{Name: "id", DataType: ads.DINT},
				{Name: "flag", DataType: ads.BOOL},
				{Name: "name", DataType: ads.STRING, Size: 6},
				{Name: "value", DataType: ads.REAL},
			},
			15, 16,
		},
		{
			"trailing pad to max alignment",
			[]ads.StructField{
				{Name: "d", DataType: ads.DINT},
				{Name: "i", DataType: ads.INT},
			},
			6, 8,
		},
		{
			"8-byte member alignment",
			[]ads.StructField{
				{Name: "l", DataType: ads.LREAL},
				{Name: "b", DataType: ads.BOOL},
			},
			9, 16,
		},
		{
			"no padding needed",
			[]ads.StructField{
				{Name: "a", DataType: ads.INT},
				{Name: "b", DataType: ads.INT},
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
	bad := []ads.StructField{{Name: "x", DataType: ads.BIGTYPE, Size: 4}}
	for _, layout := range []ads.StructLayout{ads.LayoutPacked, ads.LayoutAligned} {
		if _, err := ads.StructImageSize(layout, bad); err == nil {
			t.Errorf("StructImageSize(%s) with a BIGTYPE field: want error", layout)
		}
	}
}

// mixedFields declares the mixed encode/decode struct:
// DINT id, BOOL flag, STRING, REAL.
var mixedFields = []ads.StructField{
	{Name: "id", DataType: ads.DINT},
	{Name: "flag", DataType: ads.BOOL},
	{Name: "name", DataType: ads.STRING, Size: 6},
	{Name: "value", DataType: ads.REAL},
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
			[]ads.StructField{{Name: "n", DataType: ads.DINT}},
			[]any{int32(-42)},
		},
		{
			"WSTRING field",
			[]ads.StructField{{Name: "w", DataType: ads.WSTRING, Size: 8}},
			[]any{"ho"},
		},
		{
			"all fixed types",
			[]ads.StructField{
				{Name: "a", DataType: ads.BOOL},
				{Name: "b", DataType: ads.SINT},
				{Name: "c", DataType: ads.INT},
				{Name: "d", DataType: ads.DINT},
				{Name: "e", DataType: ads.REAL},
				{Name: "f", DataType: ads.LREAL},
				{Name: "g", DataType: ads.WORD},
				{Name: "h", DataType: ads.DWORD},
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
	dint := ads.StructField{Name: "n", DataType: ads.DINT}
	cases := []struct {
		name   string
		fields []ads.StructField
		values []any
	}{
		{"field/value count mismatch", []ads.StructField{dint}, []any{int32(1), int32(2)}},
		{"bigtype field", []ads.StructField{{Name: "x", DataType: ads.BIGTYPE, Size: 4}}, []any{[]byte{1, 2, 3, 4}}},
		{"void field", []ads.StructField{{Name: "x", DataType: ads.VOID}}, []any{nil}},
		{"unknown field", []ads.StructField{{Name: "x", DataType: 0x77}}, []any{1}},
		{"wrong go type", []ads.StructField{dint}, []any{"not int32"}},
		{"string overflow", []ads.StructField{{Name: "s", DataType: ads.STRING, Size: 2}}, []any{"toolong"}},
	}
	for _, c := range cases {
		if _, err := ads.EncodeStructValue(ads.LayoutPacked, c.fields, c.values); err == nil {
			t.Errorf("%s: EncodeStructValue: want error", c.name)
		}
	}
	// The field name shows up in the error for a bad value.
	_, err := ads.EncodeStructValue(ads.LayoutPacked,
		[]ads.StructField{{Name: "count", DataType: ads.DINT}}, []any{"bad"})
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "count") {
		t.Errorf("error = %q, want the field name", err)
	}
}

func TestDecodeStructValueErrors(t *testing.T) {
	fields := []ads.StructField{
		{Name: "n", DataType: ads.DINT},
		{Name: "s", DataType: ads.STRING, Size: 4},
	}
	// A truncated image fails.
	if _, err := ads.DecodeStructValue(ads.LayoutPacked, fields, []byte{1, 0, 0, 0, 'a'}); err == nil {
		t.Errorf("ads.DecodeStructValue truncated: want error")
	}
	// A field with no fixed wire size fails.
	if _, err := ads.DecodeStructValue(ads.LayoutAligned,
		[]ads.StructField{{Name: "x", DataType: ads.BIGTYPE, Size: 4}}, []byte{1, 2, 3, 4}); err == nil {
		t.Errorf("ads.DecodeStructValue bigtype field: want error")
	}
	// Trailing padding is tolerated: {DINT, INT} aligned is
	// 8 bytes; the fields end at 6 and the last 2 are pad.
	padded := []byte{1, 0, 0, 0, 2, 0, 0, 0}
	dec, err := ads.DecodeStructValue(ads.LayoutAligned,
		[]ads.StructField{
			{Name: "n", DataType: ads.DINT},
			{Name: "i", DataType: ads.INT},
		}, padded)
	if err != nil {
		t.Fatalf("DecodeStructValue with trailing pad: %v", err)
	}
	if len(dec) != 2 || dec[0] != int32(1) || dec[1] != int16(2) {
		t.Errorf("decoded = %v, want [1 2]", dec)
	}
}

// TestStructLayoutTC3Samples pins the TC3 default
// layout to the Beckhoff "Alignment" doc samples:
// 8-byte system alignment, natural member placement.
func TestStructLayoutTC3Samples(t *testing.T) {
	lreal := ads.StructField{Name: "r", DataType: ads.LREAL}
	dint := ads.StructField{Name: "n", DataType: ads.DINT}
	sint := ads.StructField{Name: "b", DataType: ads.SINT}
	cases := []struct {
		name   string
		fields []ads.StructField
		values []any
		size   int
		image  []byte
	}{
		{
			// Doc sample 1: LREAL@0, DINT@8, SINT@12, 3 filler.
			"ST_Test1 {LREAL,DINT,SINT}",
			[]ads.StructField{lreal, dint, sint},
			[]any{float64(1), int32(2), int8(3)},
			16,
			[]byte{0, 0, 0, 0, 0, 0, 0xF0, 0x3F, 2, 0, 0, 0, 3, 0, 0, 0},
		},
		{
			// Doc sample 2: SINT@0, DINT@4, LREAL@8.
			"ST_Test2 {SINT,DINT,LREAL}",
			[]ads.StructField{sint, dint, lreal},
			[]any{int8(3), int32(2), float64(1)},
			16,
			[]byte{3, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xF0, 0x3F},
		},
		{
			// Doc sample 3: SINT@0, LREAL@8, DINT@16, 4 filler.
			"ST_Test3 {SINT,LREAL,DINT}",
			[]ads.StructField{sint, lreal, dint},
			[]any{int8(3), float64(1), int32(2)},
			24,
			[]byte{3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xF0, 0x3F,
				2, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			// Doc sample 2 (4-byte alignment page): DWORD@0,
			// LWORD@8 under the 8-byte TC3 default.
			"{DWORD,LWORD}",
			[]ads.StructField{
				{Name: "dw", DataType: ads.DWORD},
				{Name: "lw", DataType: ads.LWORD},
			},
			[]any{uint32(1), uint64(2)},
			16,
			[]byte{1, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0},
		},
	}
	for _, c := range cases {
		n, err := ads.StructImageSize(ads.LayoutAligned, c.fields)
		if err != nil || n != c.size {
			t.Errorf("%s: aligned size = (%d, %v), want %d", c.name, n, err, c.size)
			continue
		}
		got, err := ads.EncodeStructValue(ads.LayoutAligned, c.fields, c.values)
		if err != nil {
			t.Errorf("%s: EncodeStructValue: %v", c.name, err)
			continue
		}
		if !bytes.Equal(got, c.image) {
			t.Errorf("%s: image = %x, want %x", c.name, got, c.image)
		}
	}
}

// nestedDINTs declares {DINT,DINT,DINT}: largest member
// 4, so it aligns to 4 and occupies 12 bytes.
func nestedDINTs() []ads.StructField {
	return []ads.StructField{
		{Name: "a", DataType: ads.DINT, Value: int32(1)},
		{Name: "b", DataType: ads.DINT, Value: int32(2)},
		{Name: "c", DataType: ads.DINT, Value: int32(3)},
	}
}

// TestStructNestedGolden pins nested-struct placement to
// the Beckhoff Alignment rule: a nested struct sits at a
// multiple of its largest member's alignment, capped 8.
func TestStructNestedGolden(t *testing.T) {
	cases := []struct {
		name    string
		fields  []ads.StructField
		packed  int
		aligned int
		offsets []int // aligned-layout offsets
	}{
		{
			// {SINT, n, DINT}: SINT@0, n@4 (align 4),
			// DINT@16 — 20 bytes.
			"{SINT,nested,DINT}",
			[]ads.StructField{
				{Name: "s", DataType: ads.SINT},
				ads.NestedStructField("n", nestedDINTs()),
				{Name: "d", DataType: ads.DINT},
			},
			17, 20, []int{0, 4, 16},
		},
		{
			// {BYTE, {LREAL,DINT}}: the nested struct
			// aligns to 8 — BYTE@0, nested@8, 24 bytes.
			"{BYTE,{LREAL,DINT}}",
			[]ads.StructField{
				{Name: "b", DataType: ads.BYTE},
				ads.NestedStructField("n", []ads.StructField{
					{Name: "r", DataType: ads.LREAL},
					{Name: "d", DataType: ads.DINT},
				}),
			},
			13, 24, []int{0, 8},
		},
		{
			// Nesting two levels: {LREAL, {{DINT,DINT,
			// DINT}, DINT}} — 24 bytes.
			"{LREAL,{{DINT,DINT,DINT},DINT}}",
			[]ads.StructField{
				{Name: "r", DataType: ads.LREAL},
				ads.NestedStructField("n", []ads.StructField{
					ads.NestedStructField("inner", nestedDINTs()),
					{Name: "d", DataType: ads.DINT},
				}),
			},
			24, 24, []int{0, 8},
		},
		{
			// Raw sub-image: align min(12,8)=8 — {SINT,
			// raw12} is SINT@0, raw@8, 24 bytes.
			"{SINT,raw12}",
			[]ads.StructField{
				{Name: "s", DataType: ads.SINT},
				ads.RawStructField("raw", 12, make([]byte, 12)),
			},
			13, 24, []int{0, 8},
		},
	}
	for _, c := range cases {
		packed, err := ads.StructImageSize(ads.LayoutPacked, c.fields)
		if err != nil || packed != c.packed {
			t.Errorf("%s: packed size = (%d, %v), want %d", c.name, packed, err, c.packed)
		}
		aligned, err := ads.StructImageSize(ads.LayoutAligned, c.fields)
		if err != nil || aligned != c.aligned {
			t.Errorf("%s: aligned size = (%d, %v), want %d", c.name, aligned, err, c.aligned)
		}
	}
	// The ST_RealtcTest shape: DINT@0, BOOL@4, REAL@8.
	st := []ads.StructField{
		{Name: "Counter", DataType: ads.DINT},
		{Name: "Flag", DataType: ads.BOOL},
		{Name: "Scale", DataType: ads.REAL},
	}
	n, err := ads.StructImageSize(ads.LayoutAligned, st)
	if err != nil || n != 12 {
		t.Errorf("ST_RealtcTest size = (%d, %v), want 12", n, err)
	}
	enc, err := ads.EncodeStructValue(ads.LayoutAligned, st,
		[]any{int32(7), true, float32(2.5)})
	if err != nil {
		t.Fatalf("encode ST_RealtcTest: %v", err)
	}
	// Counter LE 7 @0, Flag @4, pad @5-7, REAL 2.5 @8.
	want := []byte{7, 0, 0, 0, 1, 0, 0, 0, 0x00, 0x00, 0x20, 0x40}
	if !bytes.Equal(enc, want) {
		t.Errorf("ST_RealtcTest image = %x, want %x", enc, want)
	}
}

// TestStructNestedRoundTrips encodes and decodes nested
// and raw BIGTYPE fields under both layouts.
func TestStructNestedRoundTrips(t *testing.T) {
	inner := nestedDINTs()
	nestedSpec := []ads.StructField{
		{Name: "s", DataType: ads.SINT, Value: int8(3)},
		ads.NestedStructField("n", inner),
	}
	rawSpec := []ads.StructField{
		{Name: "s", DataType: ads.SINT, Value: int8(3)},
		ads.RawStructField("raw", 4, []byte{1, 2, 3, 4}),
	}
	for _, c := range []struct {
		name   string
		fields []ads.StructField
	}{
		{"nested", nestedSpec},
		{"raw", rawSpec},
	} {
		for _, layout := range []ads.StructLayout{ads.LayoutPacked, ads.LayoutAligned} {
			enc, err := ads.EncodeStructValue(layout, c.fields, ads.FieldValues(c.fields))
			if err != nil {
				t.Errorf("%s/%s: encode: %v", c.name, layout, err)
				continue
			}
			dec, err := ads.DecodeStructValue(layout, c.fields, enc)
			if err != nil {
				t.Errorf("%s/%s: decode: %v", c.name, layout, err)
				continue
			}
			re, err := ads.EncodeStructValue(layout, c.fields, dec)
			if err != nil {
				t.Errorf("%s/%s: re-encode: %v", c.name, layout, err)
				continue
			}
			if !bytes.Equal(re, enc) {
				t.Errorf("%s/%s: round-trip changed bytes", c.name, layout)
			}
		}
	}
	// The nested decode carries names and values.
	nestedEnc, err := ads.EncodeStructValue(ads.LayoutAligned, nestedSpec,
		ads.FieldValues(nestedSpec))
	if err != nil {
		t.Fatalf("encode nested: %v", err)
	}
	nestedDec, err := ads.DecodeStructValue(ads.LayoutAligned, nestedSpec, nestedEnc)
	if err != nil {
		t.Fatalf("decode nested: %v", err)
	}
	if nestedDec[0] != int8(3) {
		t.Errorf("outer s = %v, want int8(3)", nestedDec[0])
	}
	nested, ok := nestedDec[1].([]ads.StructField)
	if !ok || len(nested) != 3 {
		t.Fatalf("nested decode = %v (%T), want 3 fields", nestedDec[1], nestedDec[1])
	}
	for i, want := range []int32{1, 2, 3} {
		if nested[i].Name != []string{"a", "b", "c"}[i] || nested[i].Value != want {
			t.Errorf("nested[%d] = %+v, want {%s %d}", i, nested[i], nested[i].Name, want)
		}
	}
	// A raw field decodes to a copy of its image.
	rawEnc, err := ads.EncodeStructValue(ads.LayoutPacked, rawSpec,
		ads.FieldValues(rawSpec))
	if err != nil {
		t.Fatalf("encode raw: %v", err)
	}
	rawDec, err := ads.DecodeStructValue(ads.LayoutPacked, rawSpec, rawEnc)
	if err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	img, ok := rawDec[1].([]byte)
	if !ok || !bytes.Equal(img, []byte{1, 2, 3, 4}) {
		t.Errorf("raw decode = %v (%T), want [1 2 3 4]", rawDec[1], rawDec[1])
	}
}

// TestStructNestedErrors covers the BIGTYPE failure modes.
func TestStructNestedErrors(t *testing.T) {
	cases := []struct {
		name   string
		fields []ads.StructField
	}{
		{"nil value", []ads.StructField{
			{Name: "x", DataType: ads.BIGTYPE},
		}},
		{"int value", []ads.StructField{
			{Name: "x", DataType: ads.BIGTYPE, Value: 42},
		}},
		{"size mismatch", []ads.StructField{
			ads.RawStructField("raw", 4, make([]byte, 6)),
		}},
		{"bad inner field", []ads.StructField{
			ads.NestedStructField("n", []ads.StructField{
				{Name: "x", DataType: ads.VOID},
			}),
		}},
		{"bad inner size", []ads.StructField{
			ads.NestedStructField("n", []ads.StructField{
				{Name: "x", DataType: ads.WSTRING, Size: 1},
			}),
		}},
	}
	for _, c := range cases {
		if _, err := ads.EncodeStructValue(ads.LayoutAligned, c.fields,
			ads.FieldValues(c.fields)); err == nil {
			t.Errorf("%s: EncodeStructValue: want error", c.name)
		}
	}
	// Decoding a BIGTYPE field without a value also fails.
	if _, err := ads.DecodeStructValue(ads.LayoutAligned,
		[]ads.StructField{{Name: "x", DataType: ads.BIGTYPE}},
		make([]byte, 4)); err == nil {
		t.Errorf("DecodeStructValue nil BIGTYPE: want error")
	}
}

// TestStructLayoutPackModeDoc pins the pack_mode doc
// example {BOOL,BYTE,WORD,BYTE,DWORD,BYTE,BYTE,DWORD}:
// 15 bytes packed, 20 bytes aligned (TC3 default).
func TestStructLayoutPackModeDoc(t *testing.T) {
	fields := []ads.StructField{
		{Name: "b1", DataType: ads.BOOL},
		{Name: "by1", DataType: ads.BYTE},
		{Name: "w", DataType: ads.WORD},
		{Name: "by2", DataType: ads.BYTE},
		{Name: "dw", DataType: ads.DWORD},
		{Name: "by3", DataType: ads.BYTE},
		{Name: "by4", DataType: ads.BYTE},
		{Name: "dw2", DataType: ads.DWORD},
	}
	values := []any{true, uint8(1), uint16(2), uint8(3),
		uint32(4), uint8(5), uint8(6), uint32(7)}
	packed, err := ads.StructImageSize(ads.LayoutPacked, fields)
	if err != nil || packed != 15 {
		t.Errorf("packed size = (%d, %v), want 15", packed, err)
	}
	aligned, err := ads.StructImageSize(ads.LayoutAligned, fields)
	if err != nil || aligned != 20 {
		t.Errorf("aligned size = (%d, %v), want 20", aligned, err)
	}
	// Packed image: the doc's offsets 0,1,2,4,5,9,10,11.
	got, err := ads.EncodeStructValue(ads.LayoutPacked, fields, values)
	if err != nil {
		t.Fatalf("EncodeStructValue packed: %v", err)
	}
	want := []byte{1, 1, 2, 0, 3, 4, 0, 0, 0, 5, 6, 7, 0, 0, 0}
	if !bytes.Equal(got, want) {
		t.Errorf("packed image = %x, want %x", got, want)
	}
	// Aligned image: the doc's offsets 0,1,2,4,8,12,13,16.
	got, err = ads.EncodeStructValue(ads.LayoutAligned, fields, values)
	if err != nil {
		t.Fatalf("EncodeStructValue aligned: %v", err)
	}
	want = []byte{1, 1, 2, 0, 3, 0, 0, 0, 4, 0, 0, 0, 5, 6, 0, 0, 7, 0, 0, 0}
	if !bytes.Equal(got, want) {
		t.Errorf("aligned image = %x, want %x", got, want)
	}
}
