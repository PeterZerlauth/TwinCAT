// End-to-end array tests: typed whole-array IO and
// flattened element access over real TCP.
package integration

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// arrDIntImage is the wire image of the DINT array.
var arrDIntImage = []byte{7, 0, 0, 0, 8, 0, 0, 0, 9, 0, 0, 0}

func TestClientArrayRoundTrip(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	if err := s.AddArraySymbol("MAIN.arrDInt", symbol.DINT, []any{int32(7), int32(8), int32(9)}); err != nil {
		t.Fatalf("AddArraySymbol: %v", err)
	}
	c := newTestClient(t, r)

	// Whole-array typed read returns three elements.
	got, err := c.ReadArray("MAIN.arrDInt", symbol.DINT)
	if err != nil {
		t.Fatalf("ReadArray: %v", err)
	}
	if len(got) != 3 || got[0] != int32(7) || got[1] != int32(8) || got[2] != int32(9) {
		t.Errorf("ReadArray = %v (%T), want [7 8 9]", got, got)
	}

	// Raw read sees the same LE image.
	raw, err := c.ReadAny("MAIN.arrDInt")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	img, ok := raw.([]byte)
	if !ok || !bytes.Equal(img, arrDIntImage) {
		t.Errorf("Read = %v, want the array image %x", raw, arrDIntImage)
	}

	// Typed whole-array write, then read it back.
	if err := c.WriteArray("MAIN.arrDInt", symbol.DINT, []any{int32(1), int32(2), int32(3)}); err != nil {
		t.Fatalf("WriteArray: %v", err)
	}
	got, err = c.ReadArray("MAIN.arrDInt", symbol.DINT)
	if err != nil {
		t.Fatalf("ReadArray after write: %v", err)
	}
	if len(got) != 3 || got[0] != int32(1) || got[1] != int32(2) || got[2] != int32(3) {
		t.Errorf("ReadArray after write = %v, want [1 2 3]", got)
	}

	// A BOOL array round-trips the same path.
	if err := s.AddArraySymbol("MAIN.arrBool", symbol.BOOL, []any{true, false, true}); err != nil {
		t.Fatalf("AddArraySymbol bool: %v", err)
	}
	got, err = c.ReadArray("MAIN.arrBool", symbol.BOOL)
	if err != nil {
		t.Fatalf("ReadArray bool: %v", err)
	}
	if len(got) != 3 || got[0] != true || got[1] != false || got[2] != true {
		t.Errorf("ReadArray bool = %v, want [true false true]", got)
	}
}

func TestClientArrayElementAccess(t *testing.T) {
	// Element access via flattened name[i] symbols.
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	if _, err := s.Table().Add("MAIN.arrByte[0]", symbol.BYTE, []byte{0xAA}, true); err != nil {
		t.Fatalf("Add element 0: %v", err)
	}
	if _, err := s.Table().Add("MAIN.arrByte[1]", symbol.BYTE, []byte{0xBB}, true); err != nil {
		t.Fatalf("Add element 1: %v", err)
	}
	c := newTestClient(t, r)

	v, err := c.ReadAny("MAIN.arrByte[1]")
	if err != nil {
		t.Fatalf("Read element: %v", err)
	}
	if b, ok := v.(uint8); !ok || b != 0xBB {
		t.Errorf("Read element = %v (%T), want uint8(0xBB)", v, v)
	}
	if err := c.WriteAny("MAIN.arrByte[0]", uint8(0x55)); err != nil {
		t.Fatalf("Write element: %v", err)
	}
	v, err = c.ReadAny("MAIN.arrByte[0]")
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
	if err := s.AddArraySymbol("MAIN.arrDInt", symbol.DINT, []any{int32(7), int32(8), int32(9)}); err != nil {
		t.Fatalf("AddArraySymbol: %v", err)
	}
	c := newTestClient(t, r)

	// A wrong element count fails client-side.
	if err := c.WriteArray("MAIN.arrDInt", symbol.DINT, []any{int32(1)}); err == nil {
		t.Error("WriteArray with the wrong element count should fail")
	}
	// A non-array symbol is rejected by the typed API.
	if _, err := c.ReadArray("MAIN.nCounter", symbol.DINT); err == nil {
		t.Error("ReadArray on a DINT symbol should fail")
	}
	// An unknown symbol fails at the handle lookup.
	if _, err := c.ReadArray("MAIN.nope", symbol.DINT); err == nil {
		t.Error("ReadArray on an unknown symbol should fail")
	}
	// Variable-size element types are rejected.
	if err := c.WriteArray("MAIN.arrDInt", symbol.STRING, []any{"hi"}); err == nil {
		t.Error("WriteArray with a STRING element type should fail")
	}
}
