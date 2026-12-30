package symbol

import (
	"bytes"
	"reflect"
	"testing"
)

// Reflection codec tests: layout derivation, round-trips,
// golden images, and the error paths.

type rfInner struct {
	X int16
	Y uint8
}

type rfGolden struct {
	A int32
	B bool
	C [4]byte
	D float32
}

type rfRich struct {
	I      int64
	F      float64
	S      [6]byte
	W      [3]uint16
	In     rfInner
	Arr    [3]int32
	Nested [2]rfInner
}

type rfGear int16

func TestReflectType(t *testing.T) {
	cases := []struct {
		goType reflect.Type
		dt     uint32
		size   int
		ok     bool
	}{
		{reflect.TypeOf(bool(false)), BOOL, 1, true},
		{reflect.TypeOf(int8(0)), SINT, 1, true},
		{reflect.TypeOf(int16(0)), INT, 2, true},
		{reflect.TypeOf(int32(0)), DINT, 4, true},
		{reflect.TypeOf(int64(0)), LINT, 8, true},
		{reflect.TypeOf(uint8(0)), BYTE, 1, true},
		{reflect.TypeOf(uint16(0)), WORD, 2, true},
		{reflect.TypeOf(uint32(0)), DWORD, 4, true},
		{reflect.TypeOf(uint64(0)), LWORD, 8, true},
		{reflect.TypeOf(float32(0)), REAL, 4, true},
		{reflect.TypeOf(float64(0)), LREAL, 8, true},
		{reflect.TypeOf([32]byte{}), STRING, 32, true},
		{reflect.TypeOf([4]uint16{}), WSTRING, 8, true},
		{reflect.TypeOf([3]int32{}), BIGTYPE, 12, true},
		{reflect.TypeOf([2][3]int32{}), BIGTYPE, 24, true},
		{reflect.TypeOf(rfGear(0)), INT, 2, true},
		// Unsupported: variable-size, ambiguous, or empty.
		{reflect.TypeOf([]int32{}), 0, 0, false},
		{reflect.TypeOf(""), 0, 0, false},
		{reflect.TypeOf(map[string]int32{}), 0, 0, false},
		{reflect.TypeOf(int(0)), 0, 0, false},
		{reflect.TypeOf(uint(0)), 0, 0, false},
		{reflect.TypeOf([0]byte{}), 0, 0, false},
		{reflect.TypeOf(struct{}{}), 0, 0, false},
		{reflect.TypeOf(struct {
			A int32
			b int32
		}{}), 0, 0, false},
		{reflect.TypeOf((chan int32)(nil)), 0, 0, false},
		{reflect.TypeOf((*int32)(nil)), 0, 0, false},
	}
	// The rows above are layout-invariant: both layouts
	// must agree on every one of them.
	for _, layout := range []StructLayout{LayoutPacked, LayoutAligned} {
		for _, c := range cases {
			dt, size, ok := ReflectType(layout, c.goType)
			if ok != c.ok {
				t.Errorf("ReflectType(%s) ok = %v, want %v", c.goType, ok, c.ok)
				continue
			}
			if !ok {
				continue
			}
			if dt != c.dt || size != c.size {
				t.Errorf("ReflectType(%s) = 0x%X/%d, want 0x%X/%d",
					c.goType, dt, size, c.dt, c.size)
			}
		}
	}
}

// rfMixed puts a bool before an int32: packed 5,
// aligned 8 (the int32 aligns to 4).
type rfMixed struct {
	B bool
	X int32
}

// rfNest pins the Beckhoff nested rule: the inner
// struct aligns to its largest member (4), not 8.
type rfNest struct {
	S  int8
	In struct {
		A int32
		B int32
		C int32
	}
}

// TestReflectTypeLayouts pins the composite wire sizes
// under both layouts.
func TestReflectTypeLayouts(t *testing.T) {
	cases := []struct {
		goType  reflect.Type
		packed  int
		aligned int
	}{
		{reflect.TypeOf(rfInner{}), 3, 4},
		{reflect.TypeOf(rfGolden{}), 13, 16},
		{reflect.TypeOf(rfRich{}), 49, 56},
		{reflect.TypeOf(rfNamed{}), 10, 16},
		{reflect.TypeOf(rfMixed{}), 5, 8},
		{reflect.TypeOf(rfNest{}), 13, 16},
	}
	for _, c := range cases {
		_, ps, ok := ReflectType(LayoutPacked, c.goType)
		if !ok || ps != c.packed {
			t.Errorf("ReflectType(packed, %s) = %d bytes (%v), want %d",
				c.goType, ps, ok, c.packed)
		}
		_, as, ok := ReflectType(LayoutAligned, c.goType)
		if !ok || as != c.aligned {
			t.Errorf("ReflectType(aligned, %s) = %d bytes (%v), want %d",
				c.goType, as, ok, c.aligned)
		}
	}
}

func TestReflectEncodeGolden(t *testing.T) {
	v := rfGolden{A: 7, B: true, C: [4]byte{'h', 'i', 0, 0}, D: 1.5}
	got, err := ReflectEncode(LayoutPacked, reflect.TypeOf(v), reflect.ValueOf(v))
	if err != nil {
		t.Fatalf("ReflectEncode: %v", err)
	}
	want := []byte{
		7, 0, 0, 0,
		1,
		'h', 'i', 0, 0,
		0x00, 0x00, 0xC0, 0x3F,
	}
	if !bytes.Equal(got, want) {
		t.Errorf("image = %x, want %x", got, want)
	}
}

// TestReflectEncodeGoldenAligned pins the TC3 default
// layout: D aligns to 4, so three pad bytes follow C.
func TestReflectEncodeGoldenAligned(t *testing.T) {
	v := rfGolden{A: 7, B: true, C: [4]byte{'h', 'i', 0, 0}, D: 1.5}
	got, err := ReflectEncode(LayoutAligned, reflect.TypeOf(v), reflect.ValueOf(v))
	if err != nil {
		t.Fatalf("ReflectEncode: %v", err)
	}
	want := []byte{
		7, 0, 0, 0, // A @0
		1,              // B @4
		'h', 'i', 0, 0, // C @5 (strings align to 1)
		0, 0, 0, // pad @9
		0x00, 0x00, 0xC0, 0x3F, // D @12
	}
	if !bytes.Equal(got, want) {
		t.Errorf("image = %x, want %x", got, want)
	}
	// The padding gaps stay zero on decode too.
	var back rfGolden
	if err := ReflectDecode(LayoutAligned, reflect.TypeOf(back),
		reflect.ValueOf(&back).Elem(), got); err != nil {
		t.Fatalf("ReflectDecode: %v", err)
	}
	if back != v {
		t.Errorf("round-trip = %+v, want %+v", back, v)
	}
}

// TestReflectEncodeGoldenNested pins the Beckhoff nested
// rule on the wire: In aligns to 4 (its largest member),
// not min(12, 8) = 8.
func TestReflectEncodeGoldenNested(t *testing.T) {
	v := rfNest{S: 3, In: struct {
		A int32
		B int32
		C int32
	}{A: 1, B: 2, C: 3}}
	got, err := ReflectEncode(LayoutAligned, reflect.TypeOf(v), reflect.ValueOf(v))
	if err != nil {
		t.Fatalf("ReflectEncode: %v", err)
	}
	want := []byte{
		3, 0, 0, 0, // S @0, pad @1..3
		1, 0, 0, 0, // A @4
		2, 0, 0, 0, // B @8
		3, 0, 0, 0, // C @12
	}
	if !bytes.Equal(got, want) {
		t.Errorf("image = %x, want %x", got, want)
	}
	packed, err := ReflectEncode(LayoutPacked, reflect.TypeOf(v), reflect.ValueOf(v))
	if err != nil {
		t.Fatalf("ReflectEncode packed: %v", err)
	}
	wantPacked := []byte{3, 1, 0, 0, 0, 2, 0, 0, 0, 3, 0, 0, 0}
	if !bytes.Equal(packed, wantPacked) {
		t.Errorf("packed image = %x, want %x", packed, wantPacked)
	}
}

func TestReflectRoundTrip(t *testing.T) {
	v := rfRich{
		I:      -1234567890123,
		F:      2.718281828,
		S:      [6]byte{'h', 'i', 0, 0, 0, 0},
		W:      [3]uint16{'h', 'i', 0},
		In:     rfInner{X: -7, Y: 200},
		Arr:    [3]int32{1, 2, 3},
		Nested: [2]rfInner{{X: 1, Y: 2}, {X: -3, Y: 4}},
	}
	typ := reflect.TypeOf(v)
	// Both layouts round-trip; images differ, values don't.
	for _, layout := range []StructLayout{LayoutPacked, LayoutAligned} {
		img, err := ReflectEncode(layout, typ, reflect.ValueOf(v))
		if err != nil {
			t.Fatalf("ReflectEncode: %v", err)
		}
		// Encoding is deterministic.
		again, err := ReflectEncode(layout, typ, reflect.ValueOf(v))
		if err != nil || !bytes.Equal(img, again) {
			t.Fatalf("re-encode differs: %v", err)
		}
		var back rfRich
		if err := ReflectDecode(layout, typ, reflect.ValueOf(&back).Elem(), img); err != nil {
			t.Fatalf("ReflectDecode: %v", err)
		}
		if back != v {
			t.Errorf("round-trip = %+v, want %+v", back, v)
		}
	}
}

func TestReflectCharArrays(t *testing.T) {
	// [N]byte passes through raw, NULs included.
	v := rfGolden{C: [4]byte{'a', 0, 'b', 0}}
	img, err := ReflectEncode(LayoutPacked, reflect.TypeOf(v.C), reflect.ValueOf(v.C))
	if err != nil {
		t.Fatalf("encode [4]byte: %v", err)
	}
	want := []byte{'a', 0, 'b', 0}
	if !bytes.Equal(img, want) {
		t.Errorf("image = %x, want %x", img, want)
	}
	var back [4]byte
	if err := ReflectDecode(LayoutPacked, reflect.TypeOf(back), reflect.ValueOf(&back).Elem(), img); err != nil {
		t.Fatalf("decode [4]byte: %v", err)
	}
	if back != v.C {
		t.Errorf("round-trip = %v, want %v", back, v.C)
	}

	// [N]uint16 rides little-endian.
	w := [3]uint16{0x0068, 0x0069, 0}
	img, err = ReflectEncode(LayoutPacked, reflect.TypeOf(w), reflect.ValueOf(w))
	if err != nil {
		t.Fatalf("encode [3]uint16: %v", err)
	}
	wantW := []byte{0x68, 0x00, 0x69, 0x00, 0x00, 0x00}
	if !bytes.Equal(img, wantW) {
		t.Errorf("image = %x, want %x", img, wantW)
	}
}

func TestReflectNamedTypeDecode(t *testing.T) {
	// A named int16 type decodes via conversion.
	img := []byte{0xF9, 0xFF}
	var g rfGear
	if err := ReflectDecode(LayoutPacked, reflect.TypeOf(g), reflect.ValueOf(&g).Elem(), img); err != nil {
		t.Fatalf("ReflectDecode: %v", err)
	}
	if g != rfGear(-7) {
		t.Errorf("decoded = %d, want -7", g)
	}
}

func TestReflectErrors(t *testing.T) {
	sliceT := reflect.TypeOf([]int32{})
	rv := reflect.ValueOf([]int32{1})
	if _, err := ReflectEncode(LayoutPacked, sliceT, rv); err == nil {
		t.Errorf("encode of slice should fail")
	}
	if err := ReflectDecode(LayoutPacked, sliceT, rv, nil); err == nil {
		t.Errorf("decode of slice should fail")
	}

	// Type mismatch and invalid values.
	gt := reflect.TypeOf(rfGolden{})
	if _, err := ReflectEncode(LayoutPacked, gt, reflect.ValueOf(rfInner{})); err == nil {
		t.Errorf("encode with wrong type should fail")
	}
	if _, err := ReflectEncode(LayoutPacked, gt, reflect.Value{}); err == nil {
		t.Errorf("encode with invalid value should fail")
	}

	// Decode: wrong size, unsettable target.
	img, err := ReflectEncode(LayoutPacked, gt, reflect.ValueOf(rfGolden{}))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var g rfGolden
	if err := ReflectDecode(LayoutPacked, gt, reflect.ValueOf(&g).Elem(), img[:len(img)-1]); err == nil {
		t.Errorf("short image should fail")
	}
	// A non-addressable value cannot be decoded into.
	if err := ReflectDecode(LayoutPacked, gt, reflect.ValueOf(g), img); err == nil {
		t.Errorf("unsettable target should fail")
	}
}

func TestReflectBase(t *testing.T) {
	// Plain values resolve to themselves.
	base, src, err := ReflectBase(int32(5))
	if err != nil || base.Kind() != reflect.Int32 || src.Int() != 5 {
		t.Errorf("ReflectBase(int32) = %v, %v, %v", base, src, err)
	}
	// Pointers unwrap to the element.
	p := &g2{N: 9}
	base, src, err = ReflectBase(p)
	if err != nil || base != reflect.TypeOf(g2{}) || src.Field(0).Int() != 9 {
		t.Errorf("ReflectBase(ptr) = %v, %v, %v", base, src, err)
	}
	// Errors: nil, nil pointer, pointer-to-pointer.
	if _, _, err := ReflectBase(nil); err == nil {
		t.Errorf("nil should fail")
	}
	if _, _, err := ReflectBase((*g2)(nil)); err == nil {
		t.Errorf("nil pointer should fail")
	}
	pp := &p
	if _, _, err := ReflectBase(pp); err == nil {
		t.Errorf("pointer-to-pointer should fail")
	}
}

type g2 struct {
	N int32
}

type rfNamed struct {
	G rfGear
	F float64
}

func TestReflectNamedEncode(t *testing.T) {
	// A top-level named scalar encodes as its base form.
	img, err := ReflectEncode(LayoutPacked, reflect.TypeOf(rfGear(0)), reflect.ValueOf(rfGear(-7)))
	if err != nil {
		t.Fatalf("encode rfGear: %v", err)
	}
	if want := []byte{0xF9, 0xFF}; !bytes.Equal(img, want) {
		t.Errorf("image = %x, want %x", img, want)
	}

	// Named struct fields encode as their base forms.
	v := rfNamed{G: rfGear(-7), F: 1.5}
	img, err = ReflectEncode(LayoutPacked, reflect.TypeOf(v), reflect.ValueOf(v))
	if err != nil {
		t.Fatalf("encode rfNamed: %v", err)
	}
	want := []byte{0xF9, 0xFF, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xF8, 0x3F}
	if !bytes.Equal(img, want) {
		t.Errorf("image = %x, want %x", img, want)
	}
	var back rfNamed
	if err := ReflectDecode(LayoutPacked, reflect.TypeOf(back), reflect.ValueOf(&back).Elem(), img); err != nil {
		t.Fatalf("decode rfNamed: %v", err)
	}
	if back != v {
		t.Errorf("round-trip = %+v, want %+v", back, v)
	}
}

func TestScalarDT(t *testing.T) {
	if dt, ok := ScalarDT(reflect.TypeOf(int16(0))); !ok || dt != INT {
		t.Errorf("ScalarDT(int16) = 0x%X, %v, want INT, true", dt, ok)
	}
	// Composites and variable-size types give false.
	for _, v := range []any{rfInner{}, [3]int32{}, "", []int32{}, (chan int32)(nil)} {
		if _, ok := ScalarDT(reflect.TypeOf(v)); ok {
			t.Errorf("ScalarDT(%T) should fail", v)
		}
	}
}
