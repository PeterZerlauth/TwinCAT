package ads_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

func TestArrayElemSize(t *testing.T) {
	fixed := []struct {
		dt   uint32
		size int
	}{
		{ads.DTBool, 1},
		{ads.DTSInt, 1},
		{ads.DTByte, 1},
		{ads.DTInt, 2},
		{ads.DTWord, 2},
		{ads.DTDInt, 4},
		{ads.DTDWord, 4},
		{ads.DTReal, 4},
		{ads.DTLInt, 8},
		{ads.DTLWord, 8},
		{ads.DTLReal, 8},
	}
	for _, c := range fixed {
		n, ok := ads.ArrayElemSize(c.dt)
		if !ok || n != c.size {
			t.Errorf("ads.ArrayElemSize(0x%X) = (%d, %v), want (%d, true)", c.dt, n, ok, c.size)
		}
	}
	// Variable and unknown types have no fixed size.
	for _, dt := range []uint32{ads.DTVoid, ads.DTString, ads.DTWString, ads.DTBigType, 0x77} {
		if n, ok := ads.ArrayElemSize(dt); ok {
			t.Errorf("ads.ArrayElemSize(0x%X) = (%d, true), want false", dt, n)
		}
	}
}

func TestEncodeArrayValueDInt(t *testing.T) {
	got, err := ads.EncodeArrayValue(ads.DTDInt, []any{int32(1), int32(-2), int32(math.MaxInt32)})
	if err != nil {
		t.Fatalf("EncodeArrayValue: %v", err)
	}
	// Contiguous little-endian DINTs: 1, -2, MaxInt32.
	want := []byte{
		1, 0, 0, 0,
		0xFE, 0xFF, 0xFF, 0xFF,
		0xFF, 0xFF, 0xFF, 0x7F,
	}
	if !bytes.Equal(got, want) {
		t.Errorf("ads.EncodeArrayValue = %x, want %x", got, want)
	}
	dec, err := ads.DecodeArrayValue(ads.DTDInt, got)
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
		{ads.DTBool, []any{true, false, true}, []byte{1, 0, 1}},
		{ads.DTSInt, []any{int8(-1), int8(127)}, []byte{0xFF, 0x7F}},
		{ads.DTByte, []any{uint8(0xAB), uint8(1)}, []byte{0xAB, 0x01}},
		{ads.DTInt, []any{int16(-2), int16(300)}, []byte{0xFE, 0xFF, 0x2C, 0x01}},
		{ads.DTWord, []any{uint16(0x0102), uint16(0xFFFF)}, []byte{0x02, 0x01, 0xFF, 0xFF}},
		{ads.DTDWord, []any{uint32(0xDEADBEEF)}, []byte{0xEF, 0xBE, 0xAD, 0xDE}},
		{ads.DTLInt, []any{int64(1 << 40)}, []byte{0, 0, 0, 0, 0, 1, 0, 0}},
		{ads.DTLWord, []any{uint64(math.MaxUint64)}, []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}},
	}
	for _, c := range cases {
		got, err := ads.EncodeArrayValue(c.dt, c.values)
		if err != nil {
			t.Errorf("ads.EncodeArrayValue(0x%X): %v", c.dt, err)
			continue
		}
		if !bytes.Equal(got, c.want) {
			t.Errorf("ads.EncodeArrayValue(0x%X) = %x, want %x", c.dt, got, c.want)
		}
		dec, err := ads.DecodeArrayValue(c.dt, got)
		if err != nil {
			t.Errorf("ads.DecodeArrayValue(0x%X): %v", c.dt, err)
			continue
		}
		if len(dec) != len(c.values) {
			t.Errorf("ads.DecodeArrayValue(0x%X) = %v, want %d elements", c.dt, dec, len(c.values))
		}
	}
	// REAL/LREAL round-trip via re-encode, no tolerance.
	for _, c := range []struct {
		dt     uint32
		values []any
	}{
		{ads.DTReal, []any{float32(1.5), float32(-0.25)}},
		{ads.DTLReal, []any{float64(2.5)}},
	} {
		enc, err := ads.EncodeArrayValue(c.dt, c.values)
		if err != nil {
			t.Fatalf("ads.EncodeArrayValue(0x%X): %v", c.dt, err)
		}
		dec, err := ads.DecodeArrayValue(c.dt, enc)
		if err != nil {
			t.Fatalf("ads.DecodeArrayValue(0x%X): %v", c.dt, err)
		}
		re, err := ads.EncodeArrayValue(c.dt, dec)
		if err != nil {
			t.Fatalf("re-encode: %v", err)
		}
		if !bytes.Equal(re, enc) {
			t.Errorf("0x%X round-trip changed bytes: %x != %x", c.dt, re, enc)
		}
	}
}

func TestEncodeArrayValueEmpty(t *testing.T) {
	got, err := ads.EncodeArrayValue(ads.DTDInt, nil)
	if err != nil {
		t.Fatalf("ads.EncodeArrayValue(nil): %v", err)
	}
	if len(got) != 0 {
		t.Errorf("ads.EncodeArrayValue(nil) = %x, want empty", got)
	}
	dec, err := ads.DecodeArrayValue(ads.DTDInt, nil)
	if err != nil {
		t.Fatalf("ads.DecodeArrayValue(nil): %v", err)
	}
	if len(dec) != 0 {
		t.Errorf("ads.DecodeArrayValue(nil) = %v, want empty", dec)
	}
}

func TestEncodeArrayValueErrors(t *testing.T) {
	cases := []struct {
		name string
		dt   uint32
		vals []any
	}{
		{"string element", ads.DTString, []any{"hi"}},
		{"wstring element", ads.DTWString, []any{"hi"}},
		{"bigtype element", ads.DTBigType, []any{[]byte{1}}},
		{"void element", ads.DTVoid, []any{nil}},
		{"unknown type", 0x77, []any{1}},
		{"wrong go type", ads.DTDInt, []any{"not int32"}},
		{"range overflow", ads.DTSInt, []any{int(300)}}, // int is accepted but out of int8 range
	}
	for _, c := range cases {
		if _, err := ads.EncodeArrayValue(c.dt, c.vals); err == nil {
			t.Errorf("%s: EncodeArrayValue: want error", c.name)
		}
	}
	// The element index appears in the error.
	_, err := ads.EncodeArrayValue(ads.DTDInt, []any{int32(1), "bad"})
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "element 1") {
		t.Errorf("error = %q, want the element index", err)
	}
}

func TestDecodeArrayValueErrors(t *testing.T) {
	// A partial element is a protocol error.
	if _, err := ads.DecodeArrayValue(ads.DTDInt, []byte{1, 2, 3}); err == nil {
		t.Errorf("ads.DecodeArrayValue partial element: want error")
	}
	// Variable-size and unknown element types are rejected.
	if _, err := ads.DecodeArrayValue(ads.DTString, []byte{1, 2}); err == nil {
		t.Errorf("ads.DecodeArrayValue STRING: want error")
	}
	if _, err := ads.DecodeArrayValue(0x77, []byte{1}); err == nil {
		t.Errorf("ads.DecodeArrayValue unknown: want error")
	}
}
