package server_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// structFields is the main test case's fields.
var structFields = []symbol.StructField{
	symbol.Field("id", symbol.DINT, int32(7)),
	symbol.Field("flag", symbol.BOOL, true),
	symbol.StringField("name", 6, "hi"),
	symbol.Field("value", symbol.REAL, float32(1.5)),
}

// structImage is the TC3-aligned wire image of the fields:
// DINT@0, BOOL@4, STRING@5, pad@11, REAL@12.
var structImage = []byte{
	7, 0, 0, 0,
	1,
	'h', 'i', 0, 0, 0, 0,
	0,
	0x00, 0x00, 0xC0, 0x3F,
}

func TestAddStructSymbol(t *testing.T) {
	s := testServer(t)
	// The struct lands on handle 6.
	if err := s.AddStructSymbol("MAIN.st", structFields...); err != nil {
		t.Fatalf("AddStructSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.st")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if sym.DataType != symbol.BIGTYPE {
		t.Errorf("DataType = 0x%X, want BIGTYPE (structs are BIGTYPE symbols on the wire)", sym.DataType)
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

	// The wire sees an ordinary BIGTYPE symbol.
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
		0,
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
		symbol.Field("id", symbol.DINT, int32(1)),
		symbol.Field("flag", symbol.BOOL, false),
		symbol.StringField("name", 6, ""),
		symbol.Field("value", symbol.REAL, float32(0))); err != nil {
		t.Fatalf("AddReadOnlyStructSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.roSt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if sym.Writable {
		t.Errorf("Writable = true, want false")
	}
	if sym.Flags&symbol.SymFlagReadOnly == 0 {
		t.Errorf("Flags = 0x%X, want the read-only flag", sym.Flags)
	}
	// Writes are rejected with ACCESS_DENIED.
	_, resp := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 4, 9, 0, 0, 0))
	if code := rpcResult(t, resp); code != ads.ErrAccessDenied.Code {
		t.Errorf("write result = 0x%X, want ErrAccessDenied", code)
	}
}

func TestAddStructSymbolTableAPI(t *testing.T) {
	s := testServer(t)
	sym, err := s.Table().AddStructSymbol("MAIN.st2", []symbol.StructField{
		symbol.Field("id", symbol.DINT, int32(1)),
		symbol.Field("flag", symbol.BOOL, true),
		symbol.StringField("name", 6, "ab"),
		symbol.Field("value", symbol.REAL, float32(2)),
	}, false)
	if err != nil {
		t.Fatalf("AddStructSymbol: %v", err)
	}
	if sym.DataType != symbol.BIGTYPE || sym.Writable {
		t.Errorf("symbol = %+v, want BIGTYPE, read-only", sym)
	}
	if len(sym.Value) != len(structImage) {
		t.Errorf("Value = %d bytes, want %d", len(sym.Value), len(structImage))
	}
}

// nestedStructFields: {SINT, {DINT,DINT,DINT}} — the
// nested struct aligns to 4, so the aligned image is
// 16 bytes: s@0, a@4, b@8, c@12.
var nestedStructFields = []symbol.StructField{
	symbol.Field("s", symbol.SINT, int8(3)),
	symbol.NestedStructField("n", []symbol.StructField{
		symbol.Field("a", symbol.DINT, int32(1)),
		symbol.Field("b", symbol.DINT, int32(2)),
		symbol.Field("c", symbol.DINT, int32(3)),
	}),
}

// nestedStructImage is the aligned image: s@0, a@4, b@8,
// c@12 (bytes 1-3 are alignment padding).
var nestedStructImage = []byte{
	3, 0, 0, 0,
	1, 0, 0, 0,
	2, 0, 0, 0,
	3, 0, 0, 0,
}

func TestAddNestedStructSymbol(t *testing.T) {
	s := testServer(t)
	if err := s.AddStructSymbol("MAIN.nst", nestedStructFields...); err != nil {
		t.Fatalf("AddStructSymbol nested: %v", err)
	}
	sym, err := s.Table().Get("MAIN.nst")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(sym.Value, nestedStructImage) {
		t.Errorf("Value = %x, want %x", sym.Value, nestedStructImage)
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
			"bigtype non-image value",
			func() error {
				_, err := s.Table().AddStructSymbol("MAIN.a",
					[]symbol.StructField{symbol.Field("x", symbol.BIGTYPE, 42)}, true)
				return err
			},
			ads.ErrDeviceInvalidParam.Code,
		},
		{
			"empty name",
			func() error {
				return s.AddStructSymbol("",
					symbol.Field("id", symbol.DINT, int32(1)),
					symbol.Field("flag", symbol.BOOL, true),
					symbol.StringField("name", 6, ""),
					symbol.Field("value", symbol.REAL, float32(0)))
			},
			ads.ErrDeviceInvalidParam.Code,
		},
		{
			"duplicate name",
			func() error {
				fields := []symbol.StructField{
					symbol.Field("id", symbol.DINT, int32(1)),
					symbol.Field("flag", symbol.BOOL, true),
					symbol.StringField("name", 6, ""),
					symbol.Field("value", symbol.REAL, float32(0)),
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

// TestSetPackMode: SetPackMode switches struct symbols
// added afterwards to packed; the default stays aligned
// and earlier symbols keep their layout.
func TestSetPackMode(t *testing.T) {
	s := testServer(t)
	if err := s.AddStructSymbol("MAIN.st", structFields...); err != nil {
		t.Fatalf("AddStructSymbol: %v", err)
	}
	// The default layout is the TC3-aligned image.
	sym, err := s.Table().Get("MAIN.st")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(sym.Value, structImage) {
		t.Errorf("default Value = %x, want the aligned image %x", sym.Value, structImage)
	}

	// Packed: the same fields encode back-to-back (15 bytes).
	s.SetPackMode(symbol.LayoutPacked)
	if err := s.AddStructSymbol("MAIN.stPacked", structFields...); err != nil {
		t.Fatalf("AddStructSymbol packed: %v", err)
	}
	sym, err = s.Table().Get("MAIN.stPacked")
	if err != nil {
		t.Fatalf("Get packed: %v", err)
	}
	packedImage := []byte{
		7, 0, 0, 0,
		1,
		'h', 'i', 0, 0, 0, 0,
		0x00, 0x00, 0xC0, 0x3F,
	}
	if !bytes.Equal(sym.Value, packedImage) {
		t.Errorf("packed Value = %x, want %x", sym.Value, packedImage)
	}

	// Symbols added earlier keep the aligned layout.
	sym, err = s.Table().Get("MAIN.st")
	if err != nil {
		t.Fatalf("Get again: %v", err)
	}
	if !bytes.Equal(sym.Value, structImage) {
		t.Errorf("earlier Value = %x, want the aligned image %x", sym.Value, structImage)
	}

	// The table setter switches back to aligned.
	s.Table().SetPackMode(symbol.LayoutAligned)
	if _, err := s.Table().AddStructSymbol("MAIN.stAligned", []symbol.StructField{
		symbol.Field("id", symbol.DINT, int32(7)),
		symbol.Field("flag", symbol.BOOL, true),
		symbol.StringField("name", 6, "hi"),
		symbol.Field("value", symbol.REAL, float32(1.5)),
	}, true); err != nil {
		t.Fatalf("AddStructSymbol aligned: %v", err)
	}
	sym, err = s.Table().Get("MAIN.stAligned")
	if err != nil {
		t.Fatalf("Get aligned: %v", err)
	}
	if !bytes.Equal(sym.Value, structImage) {
		t.Errorf("aligned Value = %x, want %x", sym.Value, structImage)
	}
}
