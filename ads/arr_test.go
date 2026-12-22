package ads

import (
	"bytes"
	"math"
	"testing"
)

func TestArrayElemSize(t *testing.T) {
	fixed := []struct {
		dt   uint32
		size int
	}{
		{DTBool, 1},
		{DTSInt, 1},
		{DTByte, 1},
		{DTInt, 2},
		{DTWord, 2},
		{DTDInt, 4},
		{DTDWord, 4},
		{DTReal, 4},
		{DTLInt, 8},
		{DTLWord, 8},
		{DTLReal, 8},
	}
	for _, c := range fixed {
		n, ok := ArrayElemSize(c.dt)
		if !ok || n != c.size {
			t.Errorf("ArrayElemSize(0x%X) = (%d, %v), want (%d, true)", c.dt, n, ok, c.size)
		}
	}
	// Variable-size and unknown types have no fixed element size.
	for _, dt := range []uint32{DTVoid, DTString, DTWString, DTBigType, 0x77} {
		if n, ok := ArrayElemSize(dt); ok {
			t.Errorf("ArrayElemSize(0x%X) = (%d, true), want false", dt, n)
		}
	}
}

func TestEncodeArrayValueDInt(t *testing.T) {
	got, err := EncodeArrayValue(DTDInt, []any{int32(1), int32(-2), int32(math.MaxInt32)})
	if err != nil {
		t.Fatalf("EncodeArrayValue: %v", err)
	}
	// Contiguous little-endian DINTs: 1, -2 (0xFFFFFFFE), MaxInt32
	// (0x7FFFFFFF).
	want := []byte{
		1, 0, 0, 0,
		0xFE, 0xFF, 0xFF, 0xFF,
		0xFF, 0xFF, 0xFF, 0x7F,
	}
	if !bytes.Equal(got, want) {
		t.Errorf("EncodeArrayValue = %x, want %x", got, want)
	}
	dec, err := DecodeArrayValue(DTDInt, got)
	if err != nil {
		t.Fatalf("DecodeArrayValue: %v", err)
	}
	if len(dec) != 3 || dec[0] != int32(1) || dec[1] != int32(-2) || dec[2] != int32(math.MaxInt32) {
		t.Errorf("round-trip = %v, want [1 -2 MaxInt32]", dec)
	}
}

func TestEncodeArrayValueAllElementTypes(t *testing.T) {
	cases := []struct {
		dt     uint32
		values []any
		want   []byte
	}{
		{DTBool, []any{true, false, true}, []byte{1, 0, 1}},
		{DTSInt, []any{int8(-1), int8(127)}, []byte{0xFF, 0x7F}},
		{DTByte, []any{uint8(0xAB), uint8(1)}, []byte{0xAB, 0x01}},
		{DTInt, []any{int16(-2), int16(300)}, []byte{0xFE, 0xFF, 0x2C, 0x01}},
		{DTWord, []any{uint16(0x0102), uint16(0xFFFF)}, []byte{0x02, 0x01, 0xFF, 0xFF}},
		{DTDWord, []any{uint32(0xDEADBEEF)}, []byte{0xEF, 0xBE, 0xAD, 0xDE}},
		{DTLInt, []any{int64(1 << 40)}, []byte{0, 0, 0, 0, 0, 1, 0, 0}},
		{DTLWord, []any{uint64(math.MaxUint64)}, []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}},
	}
	for _, c := range cases {
		got, err := EncodeArrayValue(c.dt, c.values)
		if err != nil {
			t.Errorf("EncodeArrayValue(0x%X): %v", c.dt, err)
			continue
		}
		if !bytes.Equal(got, c.want) {
			t.Errorf("EncodeArrayValue(0x%X) = %x, want %x", c.dt, got, c.want)
		}
		dec, err := DecodeArrayValue(c.dt, got)
		if err != nil {
			t.Errorf("DecodeArrayValue(0x%X): %v", c.dt, err)
			continue
		}
		if len(dec) != len(c.values) {
			t.Errorf("DecodeArrayValue(0x%X) = %v, want %d elements", c.dt, dec, len(c.values))
		}
	}
	// REAL/LREAL round-trip through the encoding (float comparison via
	// re-encode keeps the test exact without a tolerance).
	for _, c := range []struct {
		dt     uint32
		values []any
	}{
		{DTReal, []any{float32(1.5), float32(-0.25)}},
		{DTLReal, []any{float64(2.5)}},
	} {
		enc, err := EncodeArrayValue(c.dt, c.values)
		if err != nil {
			t.Fatalf("EncodeArrayValue(0x%X): %v", c.dt, err)
		}
		dec, err := DecodeArrayValue(c.dt, enc)
		if err != nil {
			t.Fatalf("DecodeArrayValue(0x%X): %v", c.dt, err)
		}
		re, err := EncodeArrayValue(c.dt, dec)
		if err != nil {
			t.Fatalf("re-encode: %v", err)
		}
		if !bytes.Equal(re, enc) {
			t.Errorf("0x%X round-trip changed bytes: %x != %x", c.dt, re, enc)
		}
	}
}

func TestEncodeArrayValueEmpty(t *testing.T) {
	got, err := EncodeArrayValue(DTDInt, nil)
	if err != nil {
		t.Fatalf("EncodeArrayValue(nil): %v", err)
	}
	if len(got) != 0 {
		t.Errorf("EncodeArrayValue(nil) = %x, want empty", got)
	}
	dec, err := DecodeArrayValue(DTDInt, nil)
	if err != nil {
		t.Fatalf("DecodeArrayValue(nil): %v", err)
	}
	if len(dec) != 0 {
		t.Errorf("DecodeArrayValue(nil) = %v, want empty", dec)
	}
}

func TestEncodeArrayValueErrors(t *testing.T) {
	cases := []struct {
		name string
		dt   uint32
		vals []any
	}{
		{"string element", DTString, []any{"hi"}},
		{"wstring element", DTWString, []any{"hi"}},
		{"bigtype element", DTBigType, []any{[]byte{1}}},
		{"void element", DTVoid, []any{nil}},
		{"unknown type", 0x77, []any{1}},
		{"wrong go type", DTDInt, []any{"not int32"}},
		{"range overflow", DTSInt, []any{int(300)}}, // int is accepted but out of int8 range
	}
	for _, c := range cases {
		if _, err := EncodeArrayValue(c.dt, c.vals); err == nil {
			t.Errorf("%s: EncodeArrayValue: want error", c.name)
		}
	}
	// The element index shows up in the error for a bad value.
	_, err := EncodeArrayValue(DTDInt, []any{int32(1), "bad"})
	if err == nil {
		t.Fatal("want error")
	}
	if !bytes.Contains([]byte(err.Error()), []byte("element 1")) {
		t.Errorf("error = %q, want the element index", err)
	}
}

func TestDecodeArrayValueErrors(t *testing.T) {
	// A partial element is a protocol error.
	if _, err := DecodeArrayValue(DTDInt, []byte{1, 2, 3}); err == nil {
		t.Errorf("DecodeArrayValue partial element: want error")
	}
	// Variable-size and unknown element types are rejected.
	if _, err := DecodeArrayValue(DTString, []byte{1, 2}); err == nil {
		t.Errorf("DecodeArrayValue STRING: want error")
	}
	if _, err := DecodeArrayValue(0x77, []byte{1}); err == nil {
		t.Errorf("DecodeArrayValue unknown: want error")
	}
}
