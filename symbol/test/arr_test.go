package symbol_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/symbol"
)

func TestArrayElemSize(t *testing.T) {
	fixed := []struct {
		dt   uint32
		size int
	}{
		{symbol.BOOL, 1},
		{symbol.SINT, 1},
		{symbol.BYTE, 1},
		{symbol.INT, 2},
		{symbol.WORD, 2},
		{symbol.DINT, 4},
		{symbol.DWORD, 4},
		{symbol.REAL, 4},
		{symbol.LINT, 8},
		{symbol.LWORD, 8},
		{symbol.LREAL, 8},
	}
	for _, c := range fixed {
		n, ok := symbol.ArrayElemSize(c.dt)
		if !ok || n != c.size {
			t.Errorf("symbol.ArrayElemSize(0x%X) = (%d, %v), want (%d, true)", c.dt, n, ok, c.size)
		}
	}
	// Variable and unknown types have no fixed size.
	for _, dt := range []uint32{symbol.VOID, symbol.STRING, symbol.WSTRING, symbol.BIGTYPE, 0x77} {
		if n, ok := symbol.ArrayElemSize(dt); ok {
			t.Errorf("symbol.ArrayElemSize(0x%X) = (%d, true), want false", dt, n)
		}
	}
}

func TestEncodeArrayValueDInt(t *testing.T) {
	got, err := symbol.EncodeArrayValue(symbol.DINT, []any{int32(1), int32(-2), int32(math.MaxInt32)})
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
		t.Errorf("symbol.EncodeArrayValue = %x, want %x", got, want)
	}
	dec, err := symbol.DecodeArrayValue(symbol.DINT, got)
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
		{symbol.BOOL, []any{true, false, true}, []byte{1, 0, 1}},
		{symbol.SINT, []any{int8(-1), int8(127)}, []byte{0xFF, 0x7F}},
		{symbol.BYTE, []any{uint8(0xAB), uint8(1)}, []byte{0xAB, 0x01}},
		{symbol.INT, []any{int16(-2), int16(300)}, []byte{0xFE, 0xFF, 0x2C, 0x01}},
		{symbol.WORD, []any{uint16(0x0102), uint16(0xFFFF)}, []byte{0x02, 0x01, 0xFF, 0xFF}},
		{symbol.DWORD, []any{uint32(0xDEADBEEF)}, []byte{0xEF, 0xBE, 0xAD, 0xDE}},
		{symbol.LINT, []any{int64(1 << 40)}, []byte{0, 0, 0, 0, 0, 1, 0, 0}},
		{symbol.LWORD, []any{uint64(math.MaxUint64)}, []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}},
	}
	for _, c := range cases {
		got, err := symbol.EncodeArrayValue(c.dt, c.values)
		if err != nil {
			t.Errorf("symbol.EncodeArrayValue(0x%X): %v", c.dt, err)
			continue
		}
		if !bytes.Equal(got, c.want) {
			t.Errorf("symbol.EncodeArrayValue(0x%X) = %x, want %x", c.dt, got, c.want)
		}
		dec, err := symbol.DecodeArrayValue(c.dt, got)
		if err != nil {
			t.Errorf("symbol.DecodeArrayValue(0x%X): %v", c.dt, err)
			continue
		}
		if len(dec) != len(c.values) {
			t.Errorf("symbol.DecodeArrayValue(0x%X) = %v, want %d elements", c.dt, dec, len(c.values))
		}
	}
	// REAL/LREAL round-trip via re-encode, no tolerance.
	for _, c := range []struct {
		dt     uint32
		values []any
	}{
		{symbol.REAL, []any{float32(1.5), float32(-0.25)}},
		{symbol.LREAL, []any{float64(2.5)}},
	} {
		enc, err := symbol.EncodeArrayValue(c.dt, c.values)
		if err != nil {
			t.Fatalf("symbol.EncodeArrayValue(0x%X): %v", c.dt, err)
		}
		dec, err := symbol.DecodeArrayValue(c.dt, enc)
		if err != nil {
			t.Fatalf("symbol.DecodeArrayValue(0x%X): %v", c.dt, err)
		}
		re, err := symbol.EncodeArrayValue(c.dt, dec)
		if err != nil {
			t.Fatalf("re-encode: %v", err)
		}
		if !bytes.Equal(re, enc) {
			t.Errorf("0x%X round-trip changed bytes: %x != %x", c.dt, re, enc)
		}
	}
}

func TestEncodeArrayValueEmpty(t *testing.T) {
	got, err := symbol.EncodeArrayValue(symbol.DINT, nil)
	if err != nil {
		t.Fatalf("symbol.EncodeArrayValue(nil): %v", err)
	}
	if len(got) != 0 {
		t.Errorf("symbol.EncodeArrayValue(nil) = %x, want empty", got)
	}
	dec, err := symbol.DecodeArrayValue(symbol.DINT, nil)
	if err != nil {
		t.Fatalf("symbol.DecodeArrayValue(nil): %v", err)
	}
	if len(dec) != 0 {
		t.Errorf("symbol.DecodeArrayValue(nil) = %v, want empty", dec)
	}
}

func TestEncodeArrayValueErrors(t *testing.T) {
	cases := []struct {
		name string
		dt   uint32
		vals []any
	}{
		{"string element", symbol.STRING, []any{"hi"}},
		{"wstring element", symbol.WSTRING, []any{"hi"}},
		{"bigtype element", symbol.BIGTYPE, []any{[]byte{1}}},
		{"void element", symbol.VOID, []any{nil}},
		{"unknown type", 0x77, []any{1}},
		{"wrong go type", symbol.DINT, []any{"not int32"}},
		{"range overflow", symbol.SINT, []any{int(300)}}, // int is accepted but out of int8 range
	}
	for _, c := range cases {
		if _, err := symbol.EncodeArrayValue(c.dt, c.vals); err == nil {
			t.Errorf("%s: EncodeArrayValue: want error", c.name)
		}
	}
	// The element index appears in the error.
	_, err := symbol.EncodeArrayValue(symbol.DINT, []any{int32(1), "bad"})
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "element 1") {
		t.Errorf("error = %q, want the element index", err)
	}
}

func TestDecodeArrayValueErrors(t *testing.T) {
	// A partial element is a protocol error.
	if _, err := symbol.DecodeArrayValue(symbol.DINT, []byte{1, 2, 3}); err == nil {
		t.Errorf("symbol.DecodeArrayValue partial element: want error")
	}
	// Variable-size and unknown element types are rejected.
	if _, err := symbol.DecodeArrayValue(symbol.STRING, []byte{1, 2}); err == nil {
		t.Errorf("symbol.DecodeArrayValue STRING: want error")
	}
	if _, err := symbol.DecodeArrayValue(0x77, []byte{1}); err == nil {
		t.Errorf("symbol.DecodeArrayValue unknown: want error")
	}
}
