package ads_test

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestAddressEquality: == distinguishes ads.NetId and Port.
func TestAddressEquality(t *testing.T) {
	a := ads.Address{NetId: ads.NetId{192, 168, 0, 2, 1, 1}, Port: ads.PortPLC}
	b := ads.Address{NetId: ads.NetId{192, 168, 0, 2, 1, 1}, Port: ads.PortPLC}
	otherNet := ads.Address{NetId: ads.NetId{192, 168, 0, 3, 1, 1}, Port: ads.PortPLC}
	otherPort := ads.Address{NetId: ads.NetId{192, 168, 0, 2, 1, 1}, Port: ads.PortPLCTC3}

	if a != b {
		t.Errorf("identical addrs compare unequal via ==")
	}
	if a == otherNet {
		t.Errorf("addrs differing only in ads.NetId compare equal")
	}
	if a == otherPort {
		t.Errorf("addrs differing only in Port compare equal")
	}

	// The zero ads.Address is usable as a map key / sentinel.
	var zero ads.Address
	if zero != (ads.Address{}) {
		t.Errorf("zero ads.Address != ads.Address{}")
	}
}

// TestTransportPortConstants pins ads.SecurePort.
func TestTransportPortConstants(t *testing.T) {
	if ads.SecurePort != 8016 {
		t.Errorf("ads.SecurePort = %d, want 8016", ads.SecurePort)
	}
}
