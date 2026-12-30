// End-to-end PLC-driven struct tests: ReadStructAuto and
// WriteStructAuto decode from the server's 0xF00E registry
// over real TCP — no field spec on the client side.
package integration

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// autoEntries builds the registry the auto tests serve.
// Offsets follow the TC3 aligned layout: DINT@0, BOOL@4,
// STRING(6)@5, REAL@12, total 16 bytes.
func autoEntries() []symbol.DataTypeEntry {
	return []symbol.DataTypeEntry{
		{
			Version: 1, Name: "ST_Auto", TypeName: "ST_Auto",
			Size: 16, BaseTypeId: symbol.BIGTYPE,
			SubEntries: []symbol.DataTypeEntry{
				{Name: "Counter", TypeName: "DINT", Size: 4, BaseTypeId: symbol.DINT, Offset: 0},
				{Name: "Flag", TypeName: "BOOL", Size: 1, BaseTypeId: symbol.BOOL, Offset: 4},
				{Name: "Name", TypeName: "STRING(6)", Size: 6, BaseTypeId: symbol.STRING, Offset: 5},
				{Name: "Scale", TypeName: "REAL", Size: 4, BaseTypeId: symbol.REAL, Offset: 12},
			},
		},
		{
			Version: 1, Name: "ST_Pair", TypeName: "ST_Pair",
			Size: 32, BaseTypeId: symbol.BIGTYPE,
			SubEntries: []symbol.DataTypeEntry{
				{Name: "A", TypeName: "ST_Auto", Size: 16, BaseTypeId: symbol.BIGTYPE, Offset: 0},
				{Name: "B", TypeName: "ST_Auto", Size: 16, BaseTypeId: symbol.BIGTYPE, Offset: 16},
			},
		},
	}
}

// autoFields declares MAIN.st's fields; the names must
// match the ST_Auto registry entries.
var autoFields = []symbol.StructField{
	symbol.Field("Counter", symbol.DINT, int32(7)),
	symbol.Field("Flag", symbol.BOOL, true),
	symbol.StringField("Name", 6, "hi"),
	symbol.Field("Scale", symbol.REAL, float32(2.5)),
}

// autoMember returns a decoded member's value by name.
func autoMember(t *testing.T, members []client.StructMember, name string) any {
	t.Helper()
	for _, m := range members {
		if m.Name == name {
			return m.Value
		}
	}
	t.Fatalf("member %q not decoded", name)
	return nil
}

func TestClientStructAutoRoundTrip(t *testing.T) {
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	s := startGoServer(t, r)
	for _, dt := range autoEntries() {
		if err := s.Table().AddDataType(dt); err != nil {
			t.Fatalf("AddDataType %s: %v", dt.Name, err)
		}
	}
	if err := s.AddStructSymbolWithTypeName("MAIN.st", "ST_Auto", autoFields...); err != nil {
		t.Fatalf("AddStructSymbolWithTypeName: %v", err)
	}
	c := newTestClient(t, r)

	// The registry drives the decode: no field spec.
	got, err := c.ReadStructAuto("MAIN.st")
	if err != nil {
		t.Fatalf("ReadStructAuto: %v", err)
	}
	if len(got) != 4 ||
		autoMember(t, got, "Counter") != int32(7) ||
		autoMember(t, got, "Flag") != true ||
		autoMember(t, got, "Name") != "hi" ||
		autoMember(t, got, "Scale") != float32(2.5) {
		t.Errorf("ReadStructAuto = %+v, want [7 true hi 2.5]", got)
	}

	// Typed write, then the registry decode sees it back.
	if err := c.WriteStructAuto("MAIN.st", []client.StructMember{
		{Name: "Counter", Value: int32(9)},
		{Name: "Flag", Value: false},
		{Name: "Name", Value: "yo"},
		{Name: "Scale", Value: float32(-2.5)},
	}); err != nil {
		t.Fatalf("WriteStructAuto: %v", err)
	}
	raw, err := c.ReadAny("MAIN.st")
	if err != nil {
		t.Fatalf("ReadAny: %v", err)
	}
	want := []byte{
		9, 0, 0, 0,
		0,
		'y', 'o', 0, 0, 0, 0,
		0,
		0x00, 0x00, 0x20, 0xC0,
	}
	img, ok := raw.([]byte)
	if !ok || !bytes.Equal(img, want) {
		t.Errorf("raw = %v, want the written image %x", raw, want)
	}
	got, err = c.ReadStructAuto("MAIN.st")
	if err != nil {
		t.Fatalf("ReadStructAuto after write: %v", err)
	}
	if autoMember(t, got, "Counter") != int32(9) ||
		autoMember(t, got, "Scale") != float32(-2.5) {
		t.Errorf("after write = %+v", got)
	}
}

func TestClientStructAutoNested(t *testing.T) {
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	s := startGoServer(t, r)
	for _, dt := range autoEntries() {
		if err := s.Table().AddDataType(dt); err != nil {
			t.Fatalf("AddDataType %s: %v", dt.Name, err)
		}
	}
	// The pair is a raw BIGTYPE image: nested struct
	// encoding lands with step 3 of the struct work.
	pair := make([]byte, 32)
	binary.LittleEndian.PutUint32(pair[0:4], 1)   // A.Counter
	binary.LittleEndian.PutUint32(pair[16:20], 2) // B.Counter
	if _, err := s.Table().AddWithTypeName(
		"MAIN.pair", symbol.BIGTYPE, "ST_Pair", pair, true); err != nil {
		t.Fatalf("AddWithTypeName pair: %v", err)
	}
	c := newTestClient(t, r)

	got, err := c.ReadStructAuto("MAIN.pair")
	if err != nil {
		t.Fatalf("ReadStructAuto nested: %v", err)
	}
	a, ok := autoMember(t, got, "A").([]client.StructMember)
	if !ok || len(a) != 4 || a[0].Value != int32(1) {
		t.Errorf("A = %v, want the nested ST_Auto with Counter 1", autoMember(t, got, "A"))
	}
	b, ok := autoMember(t, got, "B").([]client.StructMember)
	if !ok || len(b) != 4 || b[0].Value != int32(2) {
		t.Errorf("B = %v, want the nested ST_Auto with Counter 2", autoMember(t, got, "B"))
	}

	// Write through the nested members; the raw image
	// shows the offsets the registry declared.
	if err := c.WriteStructAuto("MAIN.pair", []client.StructMember{
		{Name: "A", Value: []client.StructMember{{Name: "Counter", Value: int32(9)}}},
		{Name: "B", Value: []client.StructMember{{Name: "Scale", Value: float32(1)}}},
	}); err != nil {
		t.Fatalf("WriteStructAuto nested: %v", err)
	}
	raw, err := c.ReadAny("MAIN.pair")
	if err != nil {
		t.Fatalf("ReadAny pair: %v", err)
	}
	img, ok := raw.([]byte)
	if !ok || len(img) != 32 {
		t.Fatalf("raw = %v, want a 32-byte image", raw)
	}
	if v := binary.LittleEndian.Uint32(img[0:4]); v != 9 {
		t.Errorf("A.Counter = %d, want 9", v)
	}
	// B starts at 16; Scale sits at +12 inside ST_Auto.
	if v := binary.LittleEndian.Uint32(img[28:32]); v != 0x3F800000 {
		t.Errorf("B.Scale bits = %#x, want float32(1)", v)
	}
	for i, b := range img {
		if i < 4 || (i >= 28 && i < 32) {
			continue
		}
		if b != 0 {
			t.Errorf("image byte %d = %#x, want zero (untouched members)", i, b)
		}
	}
}

func TestClientStructAutoErrors(t *testing.T) {
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	s := startGoServer(t, r)
	c := newTestClient(t, r)

	// A non-BIGTYPE symbol is rejected before any wire
	// traffic beyond the handle.
	if _, err := c.ReadStructAuto("MAIN.nCounter"); err == nil {
		t.Error("ReadStructAuto on a DINT symbol should fail")
	}
	// An unknown symbol fails at the handle lookup.
	if _, err := c.ReadStructAuto("MAIN.nope"); err == nil {
		t.Error("ReadStructAuto on an unknown symbol should fail")
	}
	// A type missing from the registry fails the decode.
	if err := s.AddStructSymbolWithTypeName("MAIN.lone", "ST_Lone", autoFields...); err != nil {
		t.Fatalf("AddStructSymbolWithTypeName lone: %v", err)
	}
	if _, err := c.ReadStructAuto("MAIN.lone"); err == nil {
		t.Error("ReadStructAuto with an unregistered type should fail")
	}
}

// nestedPosFields: {SINT, {DINT,DINT,DINT}} — the nested
// struct aligns to 4, so the aligned image is 16 bytes:
// s@0, a@4, b@8, c@12.
var nestedPosFields = []symbol.StructField{
	symbol.Field("s", symbol.SINT, int8(3)),
	symbol.NestedStructField("n", []symbol.StructField{
		symbol.Field("a", symbol.DINT, int32(1)),
		symbol.Field("b", symbol.DINT, int32(2)),
		symbol.Field("c", symbol.DINT, int32(3)),
	}),
}

// TestClientNestedStruct exercises the positional struct
// API with a nested STRUCT field end to end: the server
// encodes the nested image, the client decodes it back to
// []StructField and writes it again.
func TestClientNestedStruct(t *testing.T) {
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	s := startGoServer(t, r)
	if err := s.AddStructSymbol("MAIN.nst", nestedPosFields...); err != nil {
		t.Fatalf("AddStructSymbol nested: %v", err)
	}
	c := newTestClient(t, r)

	got, err := c.ReadStruct("MAIN.nst", nestedPosFields...)
	if err != nil {
		t.Fatalf("ReadStruct nested: %v", err)
	}
	if len(got) != 2 || got[0] != int8(3) {
		t.Fatalf("ReadStruct = %v, want [3 nested]", got)
	}
	nested, ok := got[1].([]symbol.StructField)
	if !ok || len(nested) != 3 {
		t.Fatalf("nested = %v (%T), want 3 fields", got[1], got[1])
	}
	for i, want := range []int32{1, 2, 3} {
		if nested[i].Value != want {
			t.Errorf("nested[%d] = %+v, want value %d", i, nested[i], want)
		}
	}

	// Positional write, then the raw image shows the
	// nested alignment: s@0, a@4, b@8, c@12.
	if err := c.WriteStruct("MAIN.nst", nestedPosFields...); err != nil {
		t.Fatalf("WriteStruct nested: %v", err)
	}
	raw, err := c.ReadAny("MAIN.nst")
	if err != nil {
		t.Fatalf("ReadAny nested: %v", err)
	}
	img, ok := raw.([]byte)
	if !ok || len(img) != 16 {
		t.Fatalf("raw = %v, want a 16-byte image", raw)
	}
	want := []byte{
		3, 0, 0, 0,
		1, 0, 0, 0,
		2, 0, 0, 0,
		3, 0, 0, 0,
	}
	if !bytes.Equal(img, want) {
		t.Errorf("image = %x, want %x", img, want)
	}
}
