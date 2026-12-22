package server

import (
	"bytes"
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// arrayImage is the wire image of ARRAY[0..2] OF DINT {7, 8, 9}: three
// contiguous little-endian DINTs.
var arrayImage = []byte{
	7, 0, 0, 0,
	8, 0, 0, 0,
	9, 0, 0, 0,
}

func TestAddArraySymbol(t *testing.T) {
	s := testServer(t)
	// testServer seeds five symbols, so the array lands on handle 6.
	if err := s.AddArraySymbol("MAIN.arrDInt", ads.DTDInt, []any{int32(7), int32(8), int32(9)}); err != nil {
		t.Fatalf("AddArraySymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.arrDInt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if sym.DataType != ads.DTBigType {
		t.Errorf("DataType = 0x%X, want DTBigType (arrays are BIGTYPE symbols on the wire)", sym.DataType)
	}
	if sym.Handle != 6 {
		t.Errorf("Handle = %d, want 6", sym.Handle)
	}
	if !sym.Writable {
		t.Errorf("Writable = false, want true")
	}
	if !bytes.Equal(sym.Value, arrayImage) {
		t.Errorf("Value = %x, want %x", sym.Value, arrayImage)
	}

	// The wire sees an ordinary BIGTYPE symbol: read and write the whole
	// image by handle.
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 6, 12))
	data := rpcRespData(t, resp)
	if !bytes.Equal(data, arrayImage) {
		t.Errorf("read data = %x, want %x", data, arrayImage)
	}
	newImage := []byte{
		1, 0, 0, 0,
		2, 0, 0, 0,
		3, 0, 0, 0,
	}
	_, resp = call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 12, newImage...))
	if code := rpcResult(t, resp); code != 0 {
		t.Errorf("write result = 0x%X, want 0", code)
	}
	sym, err = s.Table().Get("MAIN.arrDInt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(sym.Value, newImage) {
		t.Errorf("table value = %x, want %x", sym.Value, newImage)
	}
	// A short write is rejected (the exact-size rule).
	_, resp = call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 8, newImage[:8]...))
	if code := rpcResult(t, resp); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("short write result = 0x%X, want ErrDeviceInvalidParam", code)
	}
}

func TestAddReadOnlyArraySymbol(t *testing.T) {
	s := testServer(t)
	if err := s.AddReadOnlyArraySymbol("MAIN.roArr", ads.DTWord, []any{uint16(1), uint16(2)}); err != nil {
		t.Fatalf("AddReadOnlyArraySymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.roArr")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if sym.Writable {
		t.Errorf("Writable = true, want false")
	}
	if sym.Flags&ads.SymFlagReadOnly == 0 {
		t.Errorf("Flags = 0x%X, want the read-only flag", sym.Flags)
	}
	// Writes are rejected with ACCESS_DENIED, like any read-only symbol.
	_, resp := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 4, 9, 0, 0, 0))
	if code := rpcResult(t, resp); code != ads.ErrAccessDenied.Code {
		t.Errorf("write result = 0x%X, want ErrAccessDenied", code)
	}
}

func TestAddArraySymbolTableAPI(t *testing.T) {
	s := testServer(t)
	sym, err := s.Table().AddArraySymbol("MAIN.arrBool", ads.DTBool, []any{true, false, true}, false)
	if err != nil {
		t.Fatalf("AddArraySymbol: %v", err)
	}
	if sym.DataType != ads.DTBigType || sym.Writable {
		t.Errorf("symbol = %+v, want DTBigType, read-only", sym)
	}
	if !bytes.Equal(sym.Value, []byte{1, 0, 1}) {
		t.Errorf("Value = %x, want 1 0 1", sym.Value)
	}
}

func TestAddArraySymbolErrors(t *testing.T) {
	s := testServer(t)
	cases := []struct {
		name string
		call func() error
		code uint32
	}{
		{
			"string element type",
			func() error {
				_, err := s.Table().AddArraySymbol("MAIN.a", ads.DTString, []any{"hi"}, true)
				return err
			},
			ads.ErrDeviceInvalidParam.Code,
		},
		{
			"unknown element type",
			func() error {
				_, err := s.Table().AddArraySymbol("MAIN.b", 0x77, []any{1}, true)
				return err
			},
			ads.ErrDeviceInvalidParam.Code,
		},
		{
			"empty name",
			func() error {
				return s.AddArraySymbol("", ads.DTDInt, []any{int32(1)})
			},
			ads.ErrDeviceInvalidParam.Code,
		},
		{
			"duplicate name",
			func() error {
				if err := s.AddArraySymbol("MAIN.dup", ads.DTDInt, []any{int32(1)}); err != nil {
					t.Fatalf("first add: %v", err)
				}
				return s.AddArraySymbol("MAIN.dup", ads.DTDInt, []any{int32(2)})
			},
			ads.ErrDeviceExists.Code,
		},
	}
	for _, c := range cases {
		err := c.call()
		var ae *ads.Error
		if !errors.As(err, &ae) || ae.Code != c.code {
			t.Errorf("%s: error = %v, want code 0x%X", c.name, err, c.code)
		}
	}
	// A failed add leaves no symbol behind.
	if _, err := s.Table().Get("MAIN.a"); err == nil {
		t.Errorf("MAIN.a should not exist after a failed add")
	}
}
