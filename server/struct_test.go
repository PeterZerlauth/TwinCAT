package server

import (
	"bytes"
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// structFields is the field declaration of the test struct: DINT id, BOOL
// flag, STRING(5) name, REAL value — a packed 15-byte image. It carries the
// main test case's values {7, true, "hi", 1.5}; the other cases declare their
// own fields inline.
var structFields = []ads.StructField{
	ads.Field("id", ads.DTDInt, int32(7)),
	ads.Field("flag", ads.DTBool, true),
	ads.StringField("name", 6, "hi"),
	ads.Field("value", ads.DTReal, float32(1.5)),
}

// structImage is the wire image of {7, true, "hi", 1.5}: DINT 7 (4) |
// BOOL 1 (1) | "hi"+NUL+pad (6) | REAL 1.5 (4).
var structImage = []byte{
	7, 0, 0, 0,
	1,
	'h', 'i', 0, 0, 0, 0,
	0x00, 0x00, 0xC0, 0x3F,
}

func TestAddStructSymbol(t *testing.T) {
	s := testServer(t)
	// testServer seeds five symbols, so the struct lands on handle 6.
	if err := s.AddStructSymbol("MAIN.st", structFields...); err != nil {
		t.Fatalf("AddStructSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.st")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if sym.DataType != ads.DTBigType {
		t.Errorf("DataType = 0x%X, want DTBigType (structs are BIGTYPE symbols on the wire)", sym.DataType)
	}
	if sym.Handle != 6 {
		t.Errorf("Handle = %d, want 6", sym.Handle)
	}
	if !sym.Writable {
		t.Errorf("Writable = false, want true")
	}
	if !bytes.Equal(sym.Value, structImage) {
		t.Errorf("Value = %x, want %x", sym.Value, structImage)
	}

	// The wire sees an ordinary BIGTYPE symbol: read the whole image.
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 6, uint32(len(structImage))))
	data := rpcRespData(t, resp)
	if !bytes.Equal(data, structImage) {
		t.Errorf("read data = %x, want %x", data, structImage)
	}

	// Write a new image and confirm the table holds it.
	newImage := []byte{
		9, 0, 0, 0,
		0,
		'x', 'y', 'z', 0, 0, 0,
		0x00, 0x00, 0x00, 0x00,
	}
	_, resp = call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, uint32(len(newImage)), newImage...))
	if code := rpcResult(t, resp); code != 0 {
		t.Errorf("write result = 0x%X, want 0", code)
	}
	sym, err = s.Table().Get("MAIN.st")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(sym.Value, newImage) {
		t.Errorf("table value = %x, want %x", sym.Value, newImage)
	}

	// A short write is rejected (the exact-size rule).
	_, resp = call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 4, newImage[:4]...))
	if code := rpcResult(t, resp); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("short write result = 0x%X, want ErrDeviceInvalidParam", code)
	}
}

func TestAddReadOnlyStructSymbol(t *testing.T) {
	s := testServer(t)
	if err := s.AddReadOnlyStructSymbol("MAIN.roSt",
		ads.Field("id", ads.DTDInt, int32(1)),
		ads.Field("flag", ads.DTBool, false),
		ads.StringField("name", 6, ""),
		ads.Field("value", ads.DTReal, float32(0))); err != nil {
		t.Fatalf("AddReadOnlyStructSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.roSt")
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

func TestAddStructSymbolTableAPI(t *testing.T) {
	s := testServer(t)
	sym, err := s.Table().AddStructSymbol("MAIN.st2", []ads.StructField{
		ads.Field("id", ads.DTDInt, int32(1)),
		ads.Field("flag", ads.DTBool, true),
		ads.StringField("name", 6, "ab"),
		ads.Field("value", ads.DTReal, float32(2)),
	}, false)
	if err != nil {
		t.Fatalf("AddStructSymbol: %v", err)
	}
	if sym.DataType != ads.DTBigType || sym.Writable {
		t.Errorf("symbol = %+v, want DTBigType, read-only", sym)
	}
	if len(sym.Value) != len(structImage) {
		t.Errorf("Value = %d bytes, want %d", len(sym.Value), len(structImage))
	}
}

func TestAddStructSymbolErrors(t *testing.T) {
	s := testServer(t)
	cases := []struct {
		name string
		call func() error
		code uint32
	}{
		{
			"bigtype field",
			func() error {
				_, err := s.Table().AddStructSymbol("MAIN.a",
					[]ads.StructField{ads.Field("x", ads.DTBigType, []byte{1, 2, 3, 4})}, true)
				return err
			},
			ads.ErrDeviceInvalidParam.Code,
		},
		{
			"empty name",
			func() error {
				return s.AddStructSymbol("",
					ads.Field("id", ads.DTDInt, int32(1)),
					ads.Field("flag", ads.DTBool, true),
					ads.StringField("name", 6, ""),
					ads.Field("value", ads.DTReal, float32(0)))
			},
			ads.ErrDeviceInvalidParam.Code,
		},
		{
			"duplicate name",
			func() error {
				fields := []ads.StructField{
					ads.Field("id", ads.DTDInt, int32(1)),
					ads.Field("flag", ads.DTBool, true),
					ads.StringField("name", 6, ""),
					ads.Field("value", ads.DTReal, float32(0)),
				}
				if err := s.AddStructSymbol("MAIN.dup", fields...); err != nil {
					t.Fatalf("first add: %v", err)
				}
				return s.AddStructSymbol("MAIN.dup", fields...)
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
