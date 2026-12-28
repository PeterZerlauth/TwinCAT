package ads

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
		{reflect.TypeOf(bool(false)), DTBool, 1, true},
		{reflect.TypeOf(int8(0)), DTSInt, 1, true},
		{reflect.TypeOf(int16(0)), DTInt, 2, true},
		{reflect.TypeOf(int32(0)), DTDInt, 4, true},
		{reflect.TypeOf(int64(0)), DTLInt, 8, true},
		{reflect.TypeOf(uint8(0)), DTByte, 1, true},
		{reflect.TypeOf(uint16(0)), DTWord, 2, true},
		{reflect.TypeOf(uint32(0)), DTDWord, 4, true},
		{reflect.TypeOf(uint64(0)), DTLWord, 8, true},
		{reflect.TypeOf(float32(0)), DTReal, 4, true},
		{reflect.TypeOf(float64(0)), DTLReal, 8, true},
		{reflect.TypeOf([32]byte{}), DTString, 32, true},
		{reflect.TypeOf([4]uint16{}), DTWString, 8, true},
		{reflect.TypeOf([3]int32{}), DTBigType, 12, true},
		{reflect.TypeOf([2][3]int32{}), DTBigType, 24, true},
		{reflect.TypeOf(rfInner{}), DTBigType, 3, true},
		{reflect.TypeOf(rfGolden{}), DTBigType, 13, true},
		{reflect.TypeOf(rfRich{}), DTBigType, 8 + 8 + 6 + 6 + 3 + 12 + 6, true},
		{reflect.TypeOf(rfGear(0)), DTInt, 2, true},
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
	for _, c := range cases {
		dt, size, ok := ReflectType(c.goType)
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

func TestReflectEncodeGolden(t *testing.T) {
	v := rfGolden{A: 7, B: true, C: [4]byte{'h', 'i', 0, 0}, D: 1.5}
	got, err := ReflectEncode(reflect.TypeOf(v), reflect.ValueOf(v))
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
	img, err := ReflectEncode(typ, reflect.ValueOf(v))
	if err != nil {
		t.Fatalf("ReflectEncode: %v", err)
	}
	// Encoding is deterministic.
	again, err := ReflectEncode(typ, reflect.ValueOf(v))
	if err != nil || !bytes.Equal(img, again) {
		t.Fatalf("re-encode differs: %v", err)
	}
	var back rfRich
	if err := ReflectDecode(typ, reflect.ValueOf(&back).Elem(), img); err != nil {
		t.Fatalf("ReflectDecode: %v", err)
	}
	if back != v {
		t.Errorf("round-trip = %+v, want %+v", back, v)
	}
}

func TestReflectCharArrays(t *testing.T) {
	// [N]byte passes through raw, NULs included.
	v := rfGolden{C: [4]byte{'a', 0, 'b', 0}}
	img, err := ReflectEncode(reflect.TypeOf(v.C), reflect.ValueOf(v.C))
	if err != nil {
		t.Fatalf("encode [4]byte: %v", err)
	}
	want := []byte{'a', 0, 'b', 0}
	if !bytes.Equal(img, want) {
		t.Errorf("image = %x, want %x", img, want)
	}
	var back [4]byte
	if err := ReflectDecode(reflect.TypeOf(back), reflect.ValueOf(&back).Elem(), img); err != nil {
		t.Fatalf("decode [4]byte: %v", err)
	}
	if back != v.C {
		t.Errorf("round-trip = %v, want %v", back, v.C)
	}

	// [N]uint16 rides little-endian.
	w := [3]uint16{0x0068, 0x0069, 0}
	img, err = ReflectEncode(reflect.TypeOf(w), reflect.ValueOf(w))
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
	if err := ReflectDecode(reflect.TypeOf(g), reflect.ValueOf(&g).Elem(), img); err != nil {
		t.Fatalf("ReflectDecode: %v", err)
	}
	if g != rfGear(-7) {
		t.Errorf("decoded = %d, want -7", g)
	}
}

func TestReflectErrors(t *testing.T) {
	sliceT := reflect.TypeOf([]int32{})
	rv := reflect.ValueOf([]int32{1})
	if _, err := ReflectEncode(sliceT, rv); err == nil {
		t.Errorf("encode of slice should fail")
	}
	if err := ReflectDecode(sliceT, rv, nil); err == nil {
		t.Errorf("decode of slice should fail")
	}

	// Type mismatch and invalid values.
	gt := reflect.TypeOf(rfGolden{})
	if _, err := ReflectEncode(gt, reflect.ValueOf(rfInner{})); err == nil {
		t.Errorf("encode with wrong type should fail")
	}
	if _, err := ReflectEncode(gt, reflect.Value{}); err == nil {
		t.Errorf("encode with invalid value should fail")
	}

	// Decode: wrong size, unsettable target.
	img, err := ReflectEncode(gt, reflect.ValueOf(rfGolden{}))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var g rfGolden
	if err := ReflectDecode(gt, reflect.ValueOf(&g).Elem(), img[:len(img)-1]); err == nil {
		t.Errorf("short image should fail")
	}
	// A non-addressable value cannot be decoded into.
	if err := ReflectDecode(gt, reflect.ValueOf(g), img); err == nil {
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
	img, err := ReflectEncode(reflect.TypeOf(rfGear(0)), reflect.ValueOf(rfGear(-7)))
	if err != nil {
		t.Fatalf("encode rfGear: %v", err)
	}
	if want := []byte{0xF9, 0xFF}; !bytes.Equal(img, want) {
		t.Errorf("image = %x, want %x", img, want)
	}

	// Named struct fields encode as their base forms.
	v := rfNamed{G: rfGear(-7), F: 1.5}
	img, err = ReflectEncode(reflect.TypeOf(v), reflect.ValueOf(v))
	if err != nil {
		t.Fatalf("encode rfNamed: %v", err)
	}
	want := []byte{0xF9, 0xFF, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xF8, 0x3F}
	if !bytes.Equal(img, want) {
		t.Errorf("image = %x, want %x", img, want)
	}
	var back rfNamed
	if err := ReflectDecode(reflect.TypeOf(back), reflect.ValueOf(&back).Elem(), img); err != nil {
		t.Fatalf("decode rfNamed: %v", err)
	}
	if back != v {
		t.Errorf("round-trip = %+v, want %+v", back, v)
	}
}

func TestScalarDT(t *testing.T) {
	if dt, ok := ScalarDT(reflect.TypeOf(int16(0))); !ok || dt != DTInt {
		t.Errorf("ScalarDT(int16) = 0x%X, %v, want DTInt, true", dt, ok)
	}
	// Composites and variable-size types give false.
	for _, v := range []any{rfInner{}, [3]int32{}, "", []int32{}, (chan int32)(nil)} {
		if _, ok := ScalarDT(reflect.TypeOf(v)); ok {
			t.Errorf("ScalarDT(%T) should fail", v)
		}
	}
}
