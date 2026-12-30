// End-to-end reflect tests: Go-typed symbols move
// across real TCP in either pack layout.
package integration

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// rfPose puts a bool before an int32: the aligned
// layout pads to 8 bytes, the packed one stays tight.
type rfPose struct {
	B bool
	X int32
}

func TestClientReflectAligned(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	p := &rfPose{B: true, X: 7}
	if err := s.AddReflectSymbol("MAIN.pose", p); err != nil {
		t.Fatalf("AddReflectSymbol: %v", err)
	}
	c := newTestClient(t, r)

	// The default layout is aligned: B @0, pad, X @4.
	want := []byte{1, 0, 0, 0, 7, 0, 0, 0}
	raw, err := c.ReadAny("MAIN.pose")
	if err != nil {
		t.Fatalf("ReadAny: %v", err)
	}
	img, ok := raw.([]byte)
	if !ok || !bytes.Equal(img, want) {
		t.Errorf("Read = %v, want the aligned image %x", raw, want)
	}

	// Typed read decodes through the same layout.
	var got rfPose
	if err := c.ReadReflect("MAIN.pose", &got); err != nil {
		t.Fatalf("ReadReflect: %v", err)
	}
	if got != (rfPose{B: true, X: 7}) {
		t.Errorf("ReadReflect = %+v, want {true 7}", got)
	}

	// A typed write decodes into the server's live value.
	if err := c.WriteReflect("MAIN.pose", rfPose{B: false, X: 9}); err != nil {
		t.Fatalf("WriteReflect: %v", err)
	}
	if *p != (rfPose{B: false, X: 9}) {
		t.Errorf("server value = %+v, want {false 9}", *p)
	}
	raw, err = c.ReadAny("MAIN.pose")
	if err != nil {
		t.Fatalf("ReadAny after write: %v", err)
	}
	img, ok = raw.([]byte)
	if !ok || !bytes.Equal(img, []byte{0, 0, 0, 0, 9, 0, 0, 0}) {
		t.Errorf("Read after write = %v, want the aligned image", raw)
	}
}

func TestClientReflectPacked(t *testing.T) {
	netID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, netID)
	s := startGoServer(t, r)
	s.SetPackMode(symbol.LayoutPacked)
	p := &rfPose{B: true, X: 7}
	if err := s.AddReflectSymbol("MAIN.poseP", p); err != nil {
		t.Fatalf("AddReflectSymbol: %v", err)
	}
	c := newTestClient(t, r)
	c.SetPackMode(symbol.LayoutPacked)

	// The packed image is tight: B @0, X @1.
	raw, err := c.ReadAny("MAIN.poseP")
	if err != nil {
		t.Fatalf("ReadAny: %v", err)
	}
	img, ok := raw.([]byte)
	if !ok || !bytes.Equal(img, []byte{1, 7, 0, 0, 0}) {
		t.Errorf("Read = %v, want the packed image 0107000000", raw)
	}

	var got rfPose
	if err := c.ReadReflect("MAIN.poseP", &got); err != nil {
		t.Fatalf("ReadReflect packed: %v", err)
	}
	if got != (rfPose{B: true, X: 7}) {
		t.Errorf("ReadReflect = %+v, want {true 7}", got)
	}
	if err := c.WriteReflect("MAIN.poseP", rfPose{B: false, X: 9}); err != nil {
		t.Fatalf("WriteReflect packed: %v", err)
	}
	if *p != (rfPose{B: false, X: 9}) {
		t.Errorf("server value = %+v, want {false 9}", *p)
	}
}
