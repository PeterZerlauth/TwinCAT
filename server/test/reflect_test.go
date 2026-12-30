package server_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Reflect symbol tests: live pointer binding, snapshot
// semantics, the P2 value sugar, and the error paths.

type rfPoint struct {
	X int32
	Y int32
}

// rfMixed puts a bool before an int32: packed 5,
// aligned 8 (the int32 aligns to 4).
type rfMixed struct {
	B bool
	X int32
}

// rfBig crosses cowCopyThreshold to exercise the
// two-phase write paths.
type rfBig struct {
	Buf [600]byte
	N   int32
}

func TestAddReflectSymbolLive(t *testing.T) {
	s := testServer(t)
	p := &rfPoint{X: 7, Y: -1}
	// The struct lands on handle 6 (testServer adds five).
	if err := s.AddReflectSymbol("MAIN.pt", p); err != nil {
		t.Fatalf("AddReflectSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.pt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if sym.DataType != symbol.BIGTYPE {
		t.Errorf("DataType = 0x%X, want BIGTYPE", sym.DataType)
	}
	if sym.Handle != 6 {
		t.Errorf("Handle = %d, want 6", sym.Handle)
	}
	if sym.TypeName != "server_test.rfPoint" {
		t.Errorf("TypeName = %q, want the Go type name", sym.TypeName)
	}
	want := []byte{7, 0, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF}
	if !bytes.Equal(sym.Value, want) {
		t.Errorf("Value = %x, want %x", sym.Value, want)
	}

	// The wire sees the packed image (one-hold path).
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 6, 8))
	if data := rpcRespData(t, resp); !bytes.Equal(data, want) {
		t.Errorf("read data = %x, want %x", data, want)
	}

	// A wire write decodes into the owner's value.
	newImg := []byte{9, 0, 0, 0, 3, 0, 0, 0}
	_, resp = call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 8, newImg...))
	if code := rpcResult(t, resp); code != 0 {
		t.Errorf("write result = 0x%X, want 0", code)
	}
	if *p != (rfPoint{X: 9, Y: 3}) {
		t.Errorf("live value = %+v, want {9 3}", *p)
	}

	// The owner's own mutation shows up on the next read.
	p.X = 11
	_, resp = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 6, 8))
	want2 := []byte{11, 0, 0, 0, 3, 0, 0, 0}
	if data := rpcRespData(t, resp); !bytes.Equal(data, want2) {
		t.Errorf("read after mutation = %x, want %x", data, want2)
	}

	// A name write (one-hold path) decodes into the value.
	data := append([]byte("MAIN.pt\x00"), newImg...)
	_, resp = call(t, s, ads.CmdWrite,
		readPayload(ads.IGrpSymValByName, 0, uint32(len(data)), data...))
	if code := rpcResult(t, resp); code != 0 {
		t.Errorf("name write result = 0x%X, want 0", code)
	}
	if *p != (rfPoint{X: 9, Y: 3}) {
		t.Errorf("live value after name write = %+v, want {9 3}", *p)
	}

	// READ_WRITE by handle returns the post-write value.
	_, payload := call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSymValByHnd, 6, 8, 1, 2, 3, 4, 5, 6, 7, 8))
	rwData := rpcRespData(t, payload)
	if want3 := []byte{1, 2, 3, 4, 5, 6, 7, 8}; !bytes.Equal(rwData, want3) {
		t.Errorf("read/write result = %x, want %x", rwData, want3)
	}
	if *p != (rfPoint{X: 0x04030201, Y: 0x08070605}) {
		t.Errorf("live value after read/write = %+v", *p)
	}
}

func TestAddReflectSymbolSnapshot(t *testing.T) {
	s := testServer(t)
	if err := s.AddReflectSymbol("MAIN.snap", int32(42)); err != nil {
		t.Fatalf("AddReflectSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.snap")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if sym.DataType != symbol.DINT || !bytes.Equal(sym.Value, []byte{42, 0, 0, 0}) {
		t.Errorf("symbol = 0x%X/%x, want DINT/2a000000", sym.DataType, sym.Value)
	}
	// A plain value is an encode-once snapshot: the write
	// lands in the table and reads return it as-is.
	_, resp := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 4, 9, 0, 0, 0))
	if code := rpcResult(t, resp); code != 0 {
		t.Errorf("write result = 0x%X, want 0", code)
	}
	_, resp = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 6, 4))
	if data := rpcRespData(t, resp); !bytes.Equal(data, []byte{9, 0, 0, 0}) {
		t.Errorf("read = %x, want the written image (no re-encode)", data)
	}
}

func TestAddReadOnlyReflectSymbol(t *testing.T) {
	s := testServer(t)
	p := &rfPoint{X: 1, Y: 2}
	if err := s.AddReadOnlyReflectSymbol("MAIN.roPt", p); err != nil {
		t.Fatalf("AddReadOnlyReflectSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.roPt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if sym.Writable || sym.Flags&symbol.SymFlagReadOnly == 0 {
		t.Errorf("symbol = %+v, want read-only", sym)
	}
	_, resp := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 8, 9, 0, 0, 0, 9, 0, 0, 0))
	if code := rpcResult(t, resp); code != ads.ErrAccessDenied.Code {
		t.Errorf("write result = 0x%X, want ErrAccessDenied", code)
	}
	if *p != (rfPoint{X: 1, Y: 2}) {
		t.Errorf("rejected write touched the value: %+v", *p)
	}
}

func TestLiveSymbolLargeWrite(t *testing.T) {
	s := testServer(t)
	b := &rfBig{N: 5}
	b.Buf[0] = 0xAA
	if err := s.AddReflectSymbol("MAIN.big", b); err != nil {
		t.Fatalf("AddReflectSymbol: %v", err)
	}
	// 604 bytes ≥ cowCopyThreshold: two-phase handle path.
	newImg := make([]byte, 604)
	for i := range newImg {
		newImg[i] = byte(i)
	}
	_, resp := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 604, newImg...))
	if code := rpcResult(t, resp); code != 0 {
		t.Fatalf("write result = 0x%X, want 0", code)
	}
	if b.Buf[5] != 5 || b.Buf[599] != newImg[599] || b.N != int32(binary.LittleEndian.Uint32(newImg[600:])) {
		t.Errorf("live value = Buf[5]=%d Buf[599]=%d N=%d, want the written image", b.Buf[5], b.Buf[599], b.N)
	}
	// The read returns the canonical re-encode, byte-identical.
	_, resp = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 6, 604))
	if data := rpcRespData(t, resp); !bytes.Equal(data, newImg) {
		t.Error("read after large write differs from the written image")
	}

	// The name path with a large value takes setTwoPhase.
	img2 := make([]byte, 604)
	for i := range img2 {
		img2[i] = 0x5A
	}
	if err := s.Table().Set("MAIN.big", img2); err != nil {
		t.Fatalf("table Set: %v", err)
	}
	if b.Buf[599] != 0x5A || b.N != 0x5A5A5A5A {
		t.Errorf("live value after name two-phase write = Buf[599]=%d N=%X", b.Buf[599], b.N)
	}
}

func TestDownloadRejectsLiveSymbol(t *testing.T) {
	s := testServer(t)
	p := &rfPoint{X: 1, Y: 2}
	if err := s.AddReflectSymbol("MAIN.pt", p); err != nil {
		t.Fatalf("AddReflectSymbol: %v", err)
	}
	// Re-declaring the live symbol is rejected.
	blob := dlEntry("MAIN.pt", "server_test.rfPoint", symbol.BIGTYPE, 8, 0, 6)
	err := s.Table().Download(blob)
	var ae *ads.Error
	if !errors.As(err, &ae) || ae.Code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("Download = %v, want ErrDeviceInvalidParam", err)
	}
	if *p != (rfPoint{X: 1, Y: 2}) {
		t.Errorf("live value changed: %+v", *p)
	}
	// A blob that skips the live symbol still applies.
	blob2 := dlEntry("MAIN.other", "DINT", symbol.DINT, 4, 0, 99)
	if err := s.Table().Download(blob2); err != nil {
		t.Fatalf("Download other: %v", err)
	}
	if _, err := s.Table().Get("MAIN.other"); err != nil {
		t.Errorf("MAIN.other missing: %v", err)
	}
}

func TestAddReflectSymbolErrors(t *testing.T) {
	s := testServer(t)
	pt := &rfPoint{X: 1, Y: 2}
	pp := &pt
	cases := []struct {
		name string
		call func() error
		code uint32
	}{
		{"nil", func() error {
			_, err := s.Table().AddReflectSymbol("MAIN.a", nil, true)
			return err
		}, ads.ErrDeviceInvalidParam.Code},
		{"nil pointer", func() error {
			_, err := s.Table().AddReflectSymbol("MAIN.b", (*rfPoint)(nil), true)
			return err
		}, ads.ErrDeviceInvalidParam.Code},
		{"pointer-to-pointer", func() error {
			_, err := s.Table().AddReflectSymbol("MAIN.c", pp, true)
			return err
		}, ads.ErrDeviceInvalidParam.Code},
		{"slice", func() error {
			_, err := s.Table().AddReflectSymbol("MAIN.d", []int32{1}, true)
			return err
		}, ads.ErrDeviceInvalidParam.Code},
		{"string", func() error {
			_, err := s.Table().AddReflectSymbol("MAIN.e", "hi", true)
			return err
		}, ads.ErrDeviceInvalidParam.Code},
		{"plain int", func() error {
			_, err := s.Table().AddReflectSymbol("MAIN.f", int(5), true)
			return err
		}, ads.ErrDeviceInvalidParam.Code},
		{"duplicate", func() error {
			if err := s.AddReflectSymbol("MAIN.dup", pt); err != nil {
				return err
			}
			_, err := s.Table().AddReflectSymbol("MAIN.dup", pt, true)
			return err
		}, ads.ErrDeviceExists.Code},
	}
	for _, c := range cases {
		err := c.call()
		var ae *ads.Error
		if !errors.As(err, &ae) || ae.Code != c.code {
			t.Errorf("%s: error = %v, want code 0x%X", c.name, err, c.code)
		}
	}
	// A failed add leaves no symbol behind.
	for _, n := range []string{"MAIN.a", "MAIN.b", "MAIN.c", "MAIN.d", "MAIN.e", "MAIN.f"} {
		if _, err := s.Table().Get(n); err == nil {
			t.Errorf("%s should not exist after a failed add", n)
		}
	}
}

func TestAddStringSymbols(t *testing.T) {
	s := testServer(t)
	if err := s.AddStringSymbol("MAIN.msg", 8, "hi"); err != nil {
		t.Fatalf("AddStringSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.msg")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	want := []byte{'h', 'i', 0, 0, 0, 0, 0, 0}
	if sym.DataType != symbol.STRING || !bytes.Equal(sym.Value, want) {
		t.Errorf("symbol = 0x%X/%x, want STRING/%x", sym.DataType, sym.Value, want)
	}
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 6, 8))
	if data := rpcRespData(t, resp); !bytes.Equal(data, want) {
		t.Errorf("read = %x, want %x", data, want)
	}
	// An oversized string is rejected.
	if err := s.AddStringSymbol("MAIN.big", 2, "hello"); err == nil {
		t.Error("AddStringSymbol with an oversized value should fail")
	}
	// The read-only variant rejects writes.
	if err := s.AddReadOnlyStringSymbol("MAIN.roMsg", 4, "ok"); err != nil {
		t.Fatalf("AddReadOnlyStringSymbol: %v", err)
	}
	_, resp = call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 7, 4, 'x', 0, 0, 0))
	if code := rpcResult(t, resp); code != ads.ErrAccessDenied.Code {
		t.Errorf("write result = 0x%X, want ErrAccessDenied", code)
	}
}

func TestAddWStringAndEnumSymbols(t *testing.T) {
	s := testServer(t)
	if err := s.AddWStringSymbol("MAIN.w", 6, "hi"); err != nil {
		t.Fatalf("AddWStringSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.w")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	want := []byte{0x68, 0x00, 0x69, 0x00, 0x00, 0x00}
	if sym.DataType != symbol.WSTRING || !bytes.Equal(sym.Value, want) {
		t.Errorf("symbol = 0x%X/%x, want WSTRING/%x", sym.DataType, sym.Value, want)
	}
	if err := s.AddEnumSymbol("MAIN.color", "E_Color", symbol.WORD, uint16(2)); err != nil {
		t.Fatalf("AddEnumSymbol: %v", err)
	}
	sym, err = s.Table().Get("MAIN.color")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if sym.DataType != symbol.WORD || sym.TypeName != "E_Color" || !bytes.Equal(sym.Value, []byte{2, 0}) {
		t.Errorf("symbol = 0x%X/%q/%x, want WORD/E_Color/0200", sym.DataType, sym.TypeName, sym.Value)
	}
	// A plain int also encodes (range-checked).
	if err := s.AddEnumSymbol("MAIN.size", "E_Size", symbol.WORD, 3); err != nil {
		t.Fatalf("AddEnumSymbol with a plain int: %v", err)
	}
	if err := s.AddReadOnlyEnumSymbol("MAIN.roColor", "E_Color", symbol.WORD, uint16(1)); err != nil {
		t.Fatalf("AddReadOnlyEnumSymbol: %v", err)
	}
}

func TestAddAcceptsGoValues(t *testing.T) {
	s := testServer(t)
	// A Go int32 encodes via its data type.
	if err := s.AddSymbol("MAIN.goVal", symbol.DINT, int32(7)); err != nil {
		t.Fatalf("AddSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.goVal")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(sym.Value, []byte{7, 0, 0, 0}) {
		t.Errorf("Value = %x, want 07000000", sym.Value)
	}
	// A plain int is range-checked.
	if err := s.AddSymbol("MAIN.goInt", symbol.WORD, int(300)); err != nil {
		t.Fatalf("AddSymbol with a plain int: %v", err)
	}
	sym, _ = s.Table().Get("MAIN.goInt")
	if !bytes.Equal(sym.Value, []byte{0x2C, 0x01}) {
		t.Errorf("Value = %x, want 2c01", sym.Value)
	}
	// []byte still passes through as the raw image.
	if err := s.AddSymbol("MAIN.raw", symbol.WORD, []byte{1, 2}); err != nil {
		t.Fatalf("AddSymbol with []byte: %v", err)
	}
	sym, _ = s.Table().Get("MAIN.raw")
	if !bytes.Equal(sym.Value, []byte{1, 2}) {
		t.Errorf("Value = %x, want 0102", sym.Value)
	}
	// A string is rejected (buffer size unknown).
	if err := s.AddSymbol("MAIN.str", symbol.STRING, "hi"); err == nil {
		t.Error("AddSymbol with a string should fail")
	}
}

// TestReflectSymbolPackMode: reflect symbols encode with
// the table's pack mode, captured when the symbol is
// added; later SetPackMode calls do not relayout them.
func TestReflectSymbolPackMode(t *testing.T) {
	s := testServer(t)
	// The default layout is aligned, the TC3 default.
	p := &rfMixed{B: true, X: 7}
	if err := s.AddReflectSymbol("MAIN.mixed", p); err != nil {
		t.Fatalf("AddReflectSymbol: %v", err)
	}
	sym, err := s.Table().Get("MAIN.mixed")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	// B @0, three pad bytes, X @4.
	want := []byte{1, 0, 0, 0, 7, 0, 0, 0}
	if !bytes.Equal(sym.Value, want) {
		t.Errorf("Value = %x, want %x", sym.Value, want)
	}
	// A wire write decodes through the aligned layout.
	newImg := []byte{0, 0, 0, 0, 9, 0, 0, 0}
	_, resp := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 8, newImg...))
	if code := rpcResult(t, resp); code != 0 {
		t.Errorf("write result = 0x%X, want 0", code)
	}
	if *p != (rfMixed{B: false, X: 9}) {
		t.Errorf("live value = %+v, want {false 9}", *p)
	}
	// SetPackMode after the add leaves MAIN.mixed aligned.
	s.SetPackMode(symbol.LayoutPacked)
	q := &rfMixed{B: true, X: 7}
	if err := s.AddReflectSymbol("MAIN.mixedPacked", q); err != nil {
		t.Fatalf("AddReflectSymbol packed: %v", err)
	}
	sym, err = s.Table().Get("MAIN.mixedPacked")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	// The packed image is tight: B @0, X @1.
	if wantPacked := []byte{1, 7, 0, 0, 0}; !bytes.Equal(sym.Value, wantPacked) {
		t.Errorf("packed Value = %x, want %x", sym.Value, wantPacked)
	}
	// The earlier symbol still re-encodes aligned.
	_, resp = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 6, 8))
	if data := rpcRespData(t, resp); !bytes.Equal(data, newImg) {
		t.Errorf("read = %x, want the aligned image %x", data, newImg)
	}
}
