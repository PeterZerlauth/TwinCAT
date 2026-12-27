package ads_test

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

func TestRpcEncodeParamFixedTypes(t *testing.T) {
	cases := []struct {
		dt   uint32
		v    any
		want []byte
	}{
		{ads.DTBool, true, []byte{1}},
		{ads.DTSInt, -2, []byte{0xFE}},
		{ads.DTWord, 0x0201, []byte{0x01, 0x02}},
		{ads.DTDInt, 42, []byte{42, 0, 0, 0}},
		{ads.DTLInt, int64(1 << 40), []byte{0, 0, 0, 0, 0, 1, 0, 0}},
		{ads.DTReal, float32(1.5), []byte{0x00, 0x00, 0xC0, 0x3F}},
	}
	for _, c := range cases {
		got, err := ads.RpcEncodeParam(c.dt, 0, c.v)
		if err != nil {
			t.Errorf("ads.RpcEncodeParam(0x%X, %v): %v", c.dt, c.v, err)
			continue
		}
		if !bytes.Equal(got, c.want) {
			t.Errorf("ads.RpcEncodeParam(0x%X, %v) = %x, want %x", c.dt, c.v, got, c.want)
		}
	}
}

func TestRpcEncodeParamStrings(t *testing.T) {
	got, err := ads.RpcEncodeParam(ads.DTString, 8, "hi")
	if err != nil {
		t.Fatalf("ads.RpcEncodeParam STRING: %v", err)
	}
	want := []byte{'h', 'i', 0, 0, 0, 0, 0, 0}
	if !bytes.Equal(got, want) {
		t.Errorf("STRING encoded = %x, want %x", got, want)
	}

	got, err = ads.RpcEncodeParam(ads.DTWString, 8, "hi")
	if err != nil {
		t.Fatalf("ads.RpcEncodeParam WSTRING: %v", err)
	}
	want = []byte{'h', 0, 'i', 0, 0, 0, 0, 0}
	if !bytes.Equal(got, want) {
		t.Errorf("WSTRING encoded = %x, want %x", got, want)
	}

	// Text that does not fit the declared buffer is an error.
	if _, err := ads.RpcEncodeParam(ads.DTString, 3, "toolong"); err == nil {
		t.Errorf("ads.RpcEncodeParam STRING overflow: want error")
	}
	// Wrong Go types are rejected.
	if _, err := ads.RpcEncodeParam(ads.DTString, 8, 42); err == nil {
		t.Errorf("ads.RpcEncodeParam STRING(int): want error")
	}
	if _, err := ads.RpcEncodeParam(ads.DTWString, 8, []byte("x")); err == nil {
		t.Errorf("ads.RpcEncodeParam WSTRING([]byte): want error")
	}
	// VOID has no encoding.
	if _, err := ads.RpcEncodeParam(ads.DTVoid, 0, nil); err == nil {
		t.Errorf("ads.RpcEncodeParam VOID: want error")
	}
	// Unknown types fail in ads.EncodeValue.
	if _, err := ads.RpcEncodeParam(0x77, 0, 1); err == nil {
		t.Errorf("ads.RpcEncodeParam(0x77): want error")
	}
}

func TestRpcEncodeParamBigType(t *testing.T) {
	src := []byte{1, 2, 3, 4}
	got, err := ads.RpcEncodeParam(ads.DTBigType, 4, src)
	if err != nil {
		t.Fatalf("ads.RpcEncodeParam BIGTYPE: %v", err)
	}
	if !bytes.Equal(got, src) {
		t.Errorf("BIGTYPE encoded = %x, want %x", got, src)
	}
	// The encoded image is a copy of the source.
	copy(src, []byte{9, 9, 9, 9})
	if bytes.Equal(got, src) {
		t.Errorf("BIGTYPE encoded shares memory with the source")
	}
	if _, err := ads.RpcEncodeParam(ads.DTBigType, 4, "not bytes"); err == nil {
		t.Errorf("ads.RpcEncodeParam BIGTYPE(string): want error")
	}
}

func TestRpcDecodeParamRoundTrip(t *testing.T) {
	cases := []struct {
		dt   uint32
		size int
		v    any
	}{
		{ads.DTBool, 0, true},
		{ads.DTSInt, 0, int8(-2)},
		{ads.DTWord, 0, uint16(0x0201)},
		{ads.DTDInt, 0, int32(42)},
		{ads.DTLInt, 0, int64(1 << 40)},
		{ads.DTReal, 0, float32(1.5)},
		{ads.DTLReal, 0, float64(2.5)},
		{ads.DTString, 8, "hi"},
		{ads.DTWString, 8, "hi"},
	}
	for _, c := range cases {
		enc, err := ads.RpcEncodeParam(c.dt, c.size, c.v)
		if err != nil {
			t.Errorf("encode 0x%X: %v", c.dt, err)
			continue
		}
		dec, err := ads.RpcDecodeParam(c.dt, enc)
		if err != nil {
			t.Errorf("decode 0x%X: %v", c.dt, err)
			continue
		}
		// Strings compare directly; numerics via re-encode.
		if s, ok := c.v.(string); ok {
			if dec != s {
				t.Errorf("0x%X round-trip = %v, want %q", c.dt, dec, s)
			}
			continue
		}
		re, err := ads.RpcEncodeParam(c.dt, c.size, dec)
		if err != nil {
			t.Errorf("re-encode 0x%X: %v", c.dt, err)
			continue
		}
		if !bytes.Equal(re, enc) {
			t.Errorf("0x%X round-trip changed bytes: %x != %x", c.dt, re, enc)
		}
	}
}

func TestRpcDecodeParamBigType(t *testing.T) {
	enc := []byte{1, 2, 3, 4}
	dec, err := ads.RpcDecodeParam(ads.DTBigType, enc)
	if err != nil {
		t.Fatalf("ads.RpcDecodeParam BIGTYPE: %v", err)
	}
	b, ok := dec.([]byte)
	if !ok {
		t.Fatalf("BIGTYPE decoded to %T, want []byte", dec)
	}
	if !bytes.Equal(b, []byte{1, 2, 3, 4}) {
		t.Errorf("BIGTYPE decoded = %x", b)
	}
	// The decoded image is a fresh copy.
	b[0] = 9
	if enc[0] != 1 {
		t.Errorf("BIGTYPE decode shares memory with the input")
	}
	if _, err := ads.RpcDecodeParam(ads.DTVoid, nil); err == nil {
		t.Errorf("ads.RpcDecodeParam VOID: want error")
	}
}

func TestRpcDecodeParamStringTruncatesAtNUL(t *testing.T) {
	// A buffer padded past the text decodes to the text only.
	got, err := ads.RpcDecodeParam(ads.DTString, []byte{'h', 'i', 0, 'x', 0, 0})
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got != "hi" {
		t.Errorf("decoded %q, want %q", got, "hi")
	}
}
