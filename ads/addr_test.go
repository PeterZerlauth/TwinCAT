package ads

import "testing"

// TestAddrEquality: == distinguishes NetId and Port.
func TestAddrEquality(t *testing.T) {
	a := Addr{NetId: NetId{192, 168, 0, 2, 1, 1}, Port: PortPLC}
	b := Addr{NetId: NetId{192, 168, 0, 2, 1, 1}, Port: PortPLC}
	otherNet := Addr{NetId: NetId{192, 168, 0, 3, 1, 1}, Port: PortPLC}
	otherPort := Addr{NetId: NetId{192, 168, 0, 2, 1, 1}, Port: PortPLCTC3}

	if a != b {
		t.Errorf("identical addrs compare unequal via ==")
	}
	if a == otherNet {
		t.Errorf("addrs differing only in NetId compare equal")
	}
	if a == otherPort {
		t.Errorf("addrs differing only in Port compare equal")
	}

	// The zero Addr is usable as a map key / sentinel.
	var zero Addr
	if zero != (Addr{}) {
		t.Errorf("zero Addr != Addr{}")
	}
}

// TestTransportPortConstants pins SecurePort.
func TestTransportPortConstants(t *testing.T) {
	if SecurePort != 8016 {
		t.Errorf("SecurePort = %d, want 8016", SecurePort)
	}
}
