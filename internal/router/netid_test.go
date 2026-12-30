package router

import (
	"net"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// TestNetIdFromIPv4 checks the pure IPv4→NetId map.
func TestNetIdFromIPv4(t *testing.T) {
	got := netIdFromIPv4(net.ParseIP("192.168.23.4").To4())
	want := ads.NetId{192, 168, 23, 4, 1, 1}
	if got != want {
		t.Errorf("netIdFromIPv4 = %v, want %v", got, want)
	}
}

// TestDeriveNetId derives from a host interface; it
// skips machines without a non-loopback IPv4.
func TestDeriveNetId(t *testing.T) {
	id, err := deriveNetId()
	if err != nil {
		t.Skipf("no non-loopback IPv4 interface: %v", err)
	}
	if id[4] != 1 || id[5] != 1 {
		t.Errorf("derived suffix = %d.%d, want 1.1", id[4], id[5])
	}
	if id[0] == 0 && id[1] == 0 && id[2] == 0 && id[3] == 0 {
		t.Errorf("derived zero IPv4 in %v", id)
	}
}
