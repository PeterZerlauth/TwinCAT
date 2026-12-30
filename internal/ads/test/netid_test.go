package ads_test

import (
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

func TestParseNetIdRoundTrip(t *testing.T) {
	n, err := ads.ParseNetId("192.168.0.2.1.1")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	if got := n.String(); got != "192.168.0.2.1.1" {
		t.Errorf("String() = %q, want %q", got, "192.168.0.2.1.1")
	}
	want := ads.NetId{192, 168, 0, 2, 1, 1}
	if n != want {
		t.Errorf("ads.NetId = %v, want %v", n, want)
	}
}

func TestParseNetIdErrors(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"five segments", "192.168.0.2.1"},
		{"seven segments", "192.168.0.2.1.1.1"},
		{"empty segment", "192..0.2.1.1"},
		{"trailing dot", "192.168.0.2.1.1."},
		{"value 256", "192.168.0.256.1.1"},
		{"value -1", "192.168.0.-1.1.1"},
		{"non numeric", "192.168.0.x.1.1"},
		{"whitespace", "192.168.0.2. 1.1"},
		{"plus sign", "192.168.0.+2.1.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ads.ParseNetId(tt.in)
			if !errors.Is(err, ads.ErrInvalidNetId) {
				t.Errorf("ads.ParseNetId(%q) error = %v, want ads.ErrInvalidNetId", tt.in, err)
			}
		})
	}
}

func TestParseNetIdBoundaries(t *testing.T) {
	n, err := ads.ParseNetId("0.0.0.0.0.0")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	if !n.IsZero() {
		t.Errorf("all-zero ads.NetId IsZero() = false")
	}
	n, err = ads.ParseNetId("255.255.255.255.255.255")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	if n.IsZero() {
		t.Errorf("all-255 ads.NetId IsZero() = true")
	}
}

func TestNetIdFromIPv4(t *testing.T) {
	n := ads.NetIdFromIPv4(0xC0A80002) // 192.168.0.2
	want := ads.NetId{192, 168, 0, 2, 1, 1}
	if n != want {
		t.Errorf("ads.NetIdFromIPv4 = %v, want %v", n, want)
	}
	if got := n.String(); got != "192.168.0.2.1.1" {
		t.Errorf("String() = %q", got)
	}
}

func TestNetIdLocalhost(t *testing.T) {
	want := ads.NetId{127, 0, 0, 1, 1, 1}
	if ads.NetIdLocalhost != want {
		t.Errorf("ads.NetIdLocalhost = %v, want %v", ads.NetIdLocalhost, want)
	}
	if got := ads.NetIdLocalhost.String(); got != "127.0.0.1.1.1" {
		t.Errorf("ads.NetIdLocalhost.String() = %q, want %q", got, "127.0.0.1.1.1")
	}
	// The dotted form parses back to the same id.
	if n, err := ads.ParseNetId("127.0.0.1.1.1"); err != nil || n != ads.NetIdLocalhost {
		t.Errorf("ads.ParseNetId(%q) = %v, %v; want %v, nil", "127.0.0.1.1.1", n, err, ads.NetIdLocalhost)
	}
	if n := ads.NetIdFromIPv4(0x7F000001); n != ads.NetIdLocalhost { // 127.0.0.1
		t.Errorf("ads.NetIdFromIPv4(127.0.0.1) = %v, want ads.NetIdLocalhost %v", n, ads.NetIdLocalhost)
	}
}

func TestNetIdMakeAbsolute(t *testing.T) {
	system := ads.NetId{10, 0, 0, 1, 1, 1}

	// Relative id (b4/b5 set) gets the system prefix.
	rel := ads.NetId{0, 0, 0, 0, 1, 1}
	got := rel.MakeAbsolute(system)
	want := ads.NetId{10, 0, 0, 1, 1, 1}
	if got != want {
		t.Errorf("MakeAbsolute relative = %v, want %v", got, want)
	}

	// Already absolute: unchanged.
	abs := ads.NetId{192, 168, 0, 2, 1, 1}
	if got := abs.MakeAbsolute(system); got != abs {
		t.Errorf("MakeAbsolute absolute = %v, want unchanged", got)
	}

	// b4/b5 not both set: unchanged (not relative).
	half := ads.NetId{0, 0, 0, 0, 1, 0}
	if got := half.MakeAbsolute(system); got != half {
		t.Errorf("MakeAbsolute half = %v, want unchanged", got)
	}

	// All zero: unchanged.
	zero := ads.NetId{}
	if got := zero.MakeAbsolute(system); got != zero {
		t.Errorf("MakeAbsolute zero = %v, want unchanged", got)
	}
}
