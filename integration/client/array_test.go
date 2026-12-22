// End-to-end array tests: the Go client reads and writes fixed-size array
// symbols the Go server registered as BIGTYPE images — whole-array typed
// IO and flattened element access — through the Go router over real TCP
// (client_test.go fixtures).
package integration

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// arrDIntImage is the wire image of ARRAY[0..2] OF DINT {7, 8, 9}.
var arrDIntImage = []byte{7, 0, 0, 0, 8, 0, 0, 0, 9, 0, 0, 0}

func TestClientArrayRoundTrip(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	if err := s.AddArraySymbol("MAIN.arrDInt", ads.DTDInt, []any{int32(7), int32(8), int32(9)}); err != nil {
		t.Fatalf("AddArraySymbol: %v", err)
	}
	c := newTestClient(t, r)

	// Typed whole-array read: the 12-byte BIGTYPE image decodes into
	// three int32 elements.
	got, err := c.ReadArray("MAIN.arrDInt", ads.DTDInt)
	if err != nil {
		t.Fatalf("ReadArray: %v", err)
	}
	if len(got) != 3 || got[0] != int32(7) || got[1] != int32(8) || got[2] != int32(9) {
		t.Errorf("ReadArray = %v (%T), want [7 8 9]", got, got)
	}

	// The raw read sees the same contiguous little-endian image.
	raw, err := c.Read("MAIN.arrDInt")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	img, ok := raw.([]byte)
	if !ok || !bytes.Equal(img, arrDIntImage) {
		t.Errorf("Read = %v, want the array image %x", raw, arrDIntImage)
	}

	// Typed whole-array write, then read it back.
	if err := c.WriteArray("MAIN.arrDInt", ads.DTDInt, []any{int32(1), int32(2), int32(3)}); err != nil {
		t.Fatalf("WriteArray: %v", err)
	}
	got, err = c.ReadArray("MAIN.arrDInt", ads.DTDInt)
	if err != nil {
		t.Fatalf("ReadArray after write: %v", err)
	}
	if len(got) != 3 || got[0] != int32(1) || got[1] != int32(2) || got[2] != int32(3) {
		t.Errorf("ReadArray after write = %v, want [1 2 3]", got)
	}

	// A BOOL array round-trips through the same path (1-byte elements).
	if err := s.AddArraySymbol("MAIN.arrBool", ads.DTBool, []any{true, false, true}); err != nil {
		t.Fatalf("AddArraySymbol bool: %v", err)
	}
	got, err = c.ReadArray("MAIN.arrBool", ads.DTBool)
	if err != nil {
		t.Fatalf("ReadArray bool: %v", err)
	}
	if len(got) != 3 || got[0] != true || got[1] != false || got[2] != true {
		t.Errorf("ReadArray bool = %v, want [true false true]", got)
	}
}

func TestClientArrayElementAccess(t *testing.T) {
	// The AdsLib element-access model (third_party/ADS/example/example.cpp):
	// single elements through flattened name[i] symbols, ordinary typed
	// symbols on the wire.
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	if _, err := s.Table().Add("MAIN.arrByte[0]", ads.DTByte, []byte{0xAA}, true); err != nil {
		t.Fatalf("Add element 0: %v", err)
	}
	if _, err := s.Table().Add("MAIN.arrByte[1]", ads.DTByte, []byte{0xBB}, true); err != nil {
		t.Fatalf("Add element 1: %v", err)
	}
	c := newTestClient(t, r)

	v, err := c.Read("MAIN.arrByte[1]")
	if err != nil {
		t.Fatalf("Read element: %v", err)
	}
	if b, ok := v.(uint8); !ok || b != 0xBB {
		t.Errorf("Read element = %v (%T), want uint8(0xBB)", v, v)
	}
	if err := c.Write("MAIN.arrByte[0]", uint8(0x55)); err != nil {
		t.Fatalf("Write element: %v", err)
	}
	v, err = c.Read("MAIN.arrByte[0]")
	if err != nil {
		t.Fatalf("Read element after write: %v", err)
	}
	if b, ok := v.(uint8); !ok || b != 0x55 {
		t.Errorf("Read element = %v, want uint8(0x55)", v)
	}
}

func TestClientArrayErrors(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	if err := s.AddArraySymbol("MAIN.arrDInt", ads.DTDInt, []any{int32(7), int32(8), int32(9)}); err != nil {
		t.Fatalf("AddArraySymbol: %v", err)
	}
	c := newTestClient(t, r)

	// A wrong element count fails client-side (the image would not match
	// the declared symbol size).
	if err := c.WriteArray("MAIN.arrDInt", ads.DTDInt, []any{int32(1)}); err == nil {
		t.Error("WriteArray with the wrong element count should fail")
	}
	// A non-array symbol is rejected by the typed API.
	if _, err := c.ReadArray("MAIN.nCounter", ads.DTDInt); err == nil {
		t.Error("ReadArray on a DINT symbol should fail")
	}
	// An unknown symbol fails at the handle lookup.
	if _, err := c.ReadArray("MAIN.nope", ads.DTDInt); err == nil {
		t.Error("ReadArray on an unknown symbol should fail")
	}
	// A variable-size element type is rejected by the codec.
	if err := c.WriteArray("MAIN.arrDInt", ads.DTString, []any{"hi"}); err == nil {
		t.Error("WriteArray with a STRING element type should fail")
	}
}
