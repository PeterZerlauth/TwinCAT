// End-to-end struct tests: the Go client reads and writes struct symbols
// the Go server registered as packed BIGTYPE images — whole-struct typed IO
// and flattened member access — through the Go router over real TCP
// (client_test.go fixtures).
package integration

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// stFields is the layout of the test struct: DINT id, BOOL flag, STRING(5)
// name, REAL value — a packed 15-byte image (no alignment padding, the
// server-defined convention documented in ads/struct.go).
var stFields = []ads.StructField{
	{Name: "id", DataType: ads.DTDInt},
	{Name: "flag", DataType: ads.DTBool},
	{Name: "name", DataType: ads.DTString, Size: 6},
	{Name: "value", DataType: ads.DTReal},
}

// stImage is the 15-byte wire image of {7, true, "hi", 1.5}.
var stImage = []byte{
	7, 0, 0, 0,
	1,
	'h', 'i', 0, 0, 0, 0,
	0x00, 0x00, 0xC0, 0x3F,
}

func TestClientStructRoundTrip(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	if err := s.AddStructSymbol("MAIN.st", stFields,
		[]any{int32(7), true, "hi", float32(1.5)}); err != nil {
		t.Fatalf("AddStructSymbol: %v", err)
	}
	c := newTestClient(t, r)

	// Typed whole-struct read: the 15-byte packed image decodes into its
	// four field values.
	got, err := c.ReadStruct("MAIN.st", stFields)
	if err != nil {
		t.Fatalf("ReadStruct: %v", err)
	}
	if len(got) != 4 || got[0] != int32(7) || got[1] != true || got[2] != "hi" || got[3] != float32(1.5) {
		t.Errorf("ReadStruct = %v, want [7 true hi 1.5]", got)
	}

	// The raw read sees the same packed little-endian image.
	raw, err := c.Read("MAIN.st")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	img, ok := raw.([]byte)
	if !ok || !bytes.Equal(img, stImage) {
		t.Errorf("Read = %v, want the struct image %x", raw, stImage)
	}

	// Typed whole-struct write, then read it back.
	if err := c.WriteStruct("MAIN.st", stFields,
		[]any{int32(9), false, "yo", float32(-2.5)}); err != nil {
		t.Fatalf("WriteStruct: %v", err)
	}
	got, err = c.ReadStruct("MAIN.st", stFields)
	if err != nil {
		t.Fatalf("ReadStruct after write: %v", err)
	}
	if len(got) != 4 || got[0] != int32(9) || got[1] != false || got[2] != "yo" || got[3] != float32(-2.5) {
		t.Errorf("ReadStruct after write = %v, want [9 false yo -2.5]", got)
	}

	// A WSTRING field round-trips through the same path (UTF-16LE buffer).
	wFields := []ads.StructField{
		{Name: "tag", DataType: ads.DTWString, Size: 8},
		{Name: "n", DataType: ads.DTWord},
	}
	if err := s.AddStructSymbol("MAIN.wst", wFields,
		[]any{"ok", uint16(7)}); err != nil {
		t.Fatalf("AddStructSymbol wstring: %v", err)
	}
	got, err = c.ReadStruct("MAIN.wst", wFields)
	if err != nil {
		t.Fatalf("ReadStruct wstring: %v", err)
	}
	if len(got) != 2 || got[0] != "ok" || got[1] != uint16(7) {
		t.Errorf("ReadStruct wstring = %v, want [ok 7]", got)
	}
}

func TestClientStructFieldAccess(t *testing.T) {
	// The AdsLib member-access model (third_party/ADS/example/example.cpp):
	// single members through flattened name.field symbols, ordinary typed
	// symbols on the wire.
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	if _, err := s.Table().Add("MAIN.st.id", ads.DTDInt, []byte{7, 0, 0, 0}, true); err != nil {
		t.Fatalf("Add id: %v", err)
	}
	if _, err := s.Table().Add("MAIN.st.name", ads.DTString, []byte("hi\x00\x00\x00\x00"), true); err != nil {
		t.Fatalf("Add name: %v", err)
	}
	c := newTestClient(t, r)

	v, err := c.Read("MAIN.st.id")
	if err != nil {
		t.Fatalf("Read id: %v", err)
	}
	if i, ok := v.(int32); !ok || i != 7 {
		t.Errorf("Read id = %v (%T), want int32(7)", v, v)
	}
	v, err = c.Read("MAIN.st.name")
	if err != nil {
		t.Fatalf("Read name: %v", err)
	}
	if str, ok := v.(string); !ok || str != "hi" {
		t.Errorf("Read name = %v (%T), want string \"hi\"", v, v)
	}
	if err := c.Write("MAIN.st.id", int32(42)); err != nil {
		t.Fatalf("Write id: %v", err)
	}
	v, err = c.Read("MAIN.st.id")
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
	if err := s.AddStructSymbol("MAIN.st", stFields,
		[]any{int32(7), true, "hi", float32(1.5)}); err != nil {
		t.Fatalf("AddStructSymbol: %v", err)
	}
	c := newTestClient(t, r)

	// A wrong field count fails client-side (the image would not match the
	// declared symbol size).
	if err := c.WriteStruct("MAIN.st", stFields, []any{int32(7), true}); err == nil {
		t.Error("WriteStruct with the wrong field count should fail")
	}
	// A non-struct symbol is rejected by the typed API.
	if _, err := c.ReadStruct("MAIN.nCounter", stFields); err == nil {
		t.Error("ReadStruct on a DINT symbol should fail")
	}
	// An unknown symbol fails at the handle lookup.
	if _, err := c.ReadStruct("MAIN.nope", stFields); err == nil {
		t.Error("ReadStruct on an unknown symbol should fail")
	}
	// A nested-composite (BIGTYPE) field is rejected at registration.
	bigFields := []ads.StructField{
		{Name: "inner", DataType: ads.DTBigType},
	}
	if err := s.AddStructSymbol("MAIN.nested", bigFields, []any{[]byte{1}}); err == nil {
		t.Error("AddStructSymbol with a BIGTYPE field should fail")
	}
}
