// End-to-end struct tests: typed whole-struct IO
// and flattened member access over real TCP.
package integration

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// stFields declares the test struct's four fields.
// DINT id, BOOL flag, STRING name, REAL value.
var stFields = []symbol.StructField{
	symbol.Field("id", symbol.DINT, int32(7)),
	symbol.Field("flag", symbol.BOOL, true),
	symbol.StringField("name", 6, "hi"),
	symbol.Field("value", symbol.REAL, float32(1.5)),
}

// stImage is the 16-byte TC3-aligned image of stFields:
// DINT@0, BOOL@4, STRING@5, pad@11, REAL@12.
var stImage = []byte{
	7, 0, 0, 0,
	1,
	'h', 'i', 0, 0, 0, 0,
	0,
	0x00, 0x00, 0xC0, 0x3F,
}

func TestClientStructRoundTrip(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	if err := s.AddStructSymbol("MAIN.st", stFields...); err != nil {
		t.Fatalf("AddStructSymbol: %v", err)
	}
	c := newTestClient(t, r)

	// Whole-struct typed read decodes four fields.
	got, err := c.ReadStruct("MAIN.st", stFields...)
	if err != nil {
		t.Fatalf("ReadStruct: %v", err)
	}
	if len(got) != 4 || got[0] != int32(7) || got[1] != true || got[2] != "hi" || got[3] != float32(1.5) {
		t.Errorf("ReadStruct = %v, want [7 true hi 1.5]", got)
	}

	// Raw read sees the same aligned LE image.
	raw, err := c.ReadAny("MAIN.st")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	img, ok := raw.([]byte)
	if !ok || !bytes.Equal(img, stImage) {
		t.Errorf("Read = %v, want the struct image %x", raw, stImage)
	}

	// Typed whole-struct write, then read it back.
	if err := c.WriteStruct("MAIN.st",
		symbol.Field("id", symbol.DINT, int32(9)),
		symbol.Field("flag", symbol.BOOL, false),
		symbol.StringField("name", 6, "yo"),
		symbol.Field("value", symbol.REAL, float32(-2.5))); err != nil {
		t.Fatalf("WriteStruct: %v", err)
	}
	got, err = c.ReadStruct("MAIN.st", stFields...)
	if err != nil {
		t.Fatalf("ReadStruct after write: %v", err)
	}
	if len(got) != 4 || got[0] != int32(9) || got[1] != false || got[2] != "yo" || got[3] != float32(-2.5) {
		t.Errorf("ReadStruct after write = %v, want [9 false yo -2.5]", got)
	}

	// A WSTRING field round-trips the same path.
	wFields := []symbol.StructField{
		symbol.WStringField("tag", 8, "ok"),
		symbol.Field("n", symbol.WORD, uint16(7)),
	}
	if err := s.AddStructSymbol("MAIN.wst", wFields...); err != nil {
		t.Fatalf("AddStructSymbol wstring: %v", err)
	}
	got, err = c.ReadStruct("MAIN.wst", wFields...)
	if err != nil {
		t.Fatalf("ReadStruct wstring: %v", err)
	}
	if len(got) != 2 || got[0] != "ok" || got[1] != uint16(7) {
		t.Errorf("ReadStruct wstring = %v, want [ok 7]", got)
	}
}

func TestClientStructFieldAccess(t *testing.T) {
	// Member access via flattened name.field symbols.
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	if _, err := s.Table().Add("MAIN.st.id", symbol.DINT, []byte{7, 0, 0, 0}, true); err != nil {
		t.Fatalf("Add id: %v", err)
	}
	if _, err := s.Table().Add("MAIN.st.name", symbol.STRING, []byte("hi\x00\x00\x00\x00"), true); err != nil {
		t.Fatalf("Add name: %v", err)
	}
	c := newTestClient(t, r)

	v, err := c.ReadAny("MAIN.st.id")
	if err != nil {
		t.Fatalf("Read id: %v", err)
	}
	if i, ok := v.(int32); !ok || i != 7 {
		t.Errorf("Read id = %v (%T), want int32(7)", v, v)
	}
	v, err = c.ReadAny("MAIN.st.name")
	if err != nil {
		t.Fatalf("Read name: %v", err)
	}
	if str, ok := v.(string); !ok || str != "hi" {
		t.Errorf("Read name = %v (%T), want string \"hi\"", v, v)
	}
	if err := c.WriteAny("MAIN.st.id", int32(42)); err != nil {
		t.Fatalf("Write id: %v", err)
	}
	v, err = c.ReadAny("MAIN.st.id")
	if err != nil {
		t.Fatalf("Read id after write: %v", err)
	}
	if i, ok := v.(int32); !ok || i != 42 {
		t.Errorf("Read id = %v, want int32(42)", v)
	}
}

func TestClientStructErrors(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	if err := s.AddStructSymbol("MAIN.st", stFields...); err != nil {
		t.Fatalf("AddStructSymbol: %v", err)
	}
	c := newTestClient(t, r)

	// A wrong field count fails client-side.
	if err := c.WriteStruct("MAIN.st",
		symbol.Field("id", symbol.DINT, int32(7)),
		symbol.Field("flag", symbol.BOOL, true)); err == nil {
		t.Error("WriteStruct with the wrong field count should fail")
	}
	// A non-struct symbol is rejected by the typed API.
	if _, err := c.ReadStruct("MAIN.nCounter", stFields...); err == nil {
		t.Error("ReadStruct on a DINT symbol should fail")
	}
	// An unknown symbol fails at the handle lookup.
	if _, err := c.ReadStruct("MAIN.nope", stFields...); err == nil {
		t.Error("ReadStruct on an unknown symbol should fail")
	}
	// A BIGTYPE field with a non-image value fails; a
	// []StructField or []byte value is a valid nested/raw
	// struct (covered by TestClientNestedStruct).
	if err := s.AddStructSymbol("MAIN.nested",
		symbol.Field("inner", symbol.BIGTYPE, 42)); err == nil {
		t.Error("AddStructSymbol with a non-image BIGTYPE value should fail")
	}
}
