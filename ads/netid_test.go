package ads

import (
	"errors"
	"testing"
)

func TestParseNetIdRoundTrip(t *testing.T) {
	n, err := ParseNetId("192.168.0.2.1.1")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	if got := n.String(); got != "192.168.0.2.1.1" {
		t.Errorf("String() = %q, want %q", got, "192.168.0.2.1.1")
	}
	want := NetId{192, 168, 0, 2, 1, 1}
	if n != want {
		t.Errorf("NetId = %v, want %v", n, want)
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
			_, err := ParseNetId(tt.in)
			if !errors.Is(err, ErrInvalidNetId) {
				t.Errorf("ParseNetId(%q) error = %v, want ErrInvalidNetId", tt.in, err)
			}
		})
	}
}

func TestParseNetIdBoundaries(t *testing.T) {
	n, err := ParseNetId("0.0.0.0.0.0")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	if !n.IsZero() {
		t.Errorf("all-zero NetId IsZero() = false")
	}
	n, err = ParseNetId("255.255.255.255.255.255")
	if err != nil {
		t.Fatalf("ParseNetId: %v", err)
	}
	if n.IsZero() {
		t.Errorf("all-255 NetId IsZero() = true")
	}
}

func TestNetIdFromIPv4(t *testing.T) {
	n := NetIdFromIPv4(0xC0A80002) // 192.168.0.2
	want := NetId{192, 168, 0, 2, 1, 1}
	if n != want {
		t.Errorf("NetIdFromIPv4 = %v, want %v", n, want)
	}
	if got := n.String(); got != "192.168.0.2.1.1" {
		t.Errorf("String() = %q", got)
	}
}

func TestNetIdLocalhost(t *testing.T) {
	want := NetId{127, 0, 0, 1, 1, 1}
	if NetIdLocalhost != want {
		t.Errorf("NetIdLocalhost = %v, want %v", NetIdLocalhost, want)
	}
	if got := NetIdLocalhost.String(); got != "127.0.0.1.1.1" {
		t.Errorf("NetIdLocalhost.String() = %q, want %q", got, "127.0.0.1.1.1")
	}
	// The dotted form parses back to the same id.
	if n, err := ParseNetId("127.0.0.1.1.1"); err != nil || n != NetIdLocalhost {
		t.Errorf("ParseNetId(%q) = %v, %v; want %v, nil", "127.0.0.1.1.1", n, err, NetIdLocalhost)
	}
	// It is exactly the NetIdFromIPv4 form of the loopback address.
	if n := NetIdFromIPv4(0x7F000001); n != NetIdLocalhost { // 127.0.0.1
		t.Errorf("NetIdFromIPv4(127.0.0.1) = %v, want NetIdLocalhost %v", n, NetIdLocalhost)
	}
}

func TestNetIdMakeAbsolute(t *testing.T) {
	system := NetId{10, 0, 0, 1, 1, 1}

	// Relative id (b0..b3 zero, b4/b5 set) gets the system prefix.
	rel := NetId{0, 0, 0, 0, 1, 1}
	got := rel.MakeAbsolute(system)
	want := NetId{10, 0, 0, 1, 1, 1}
	if got != want {
		t.Errorf("MakeAbsolute relative = %v, want %v", got, want)
	}

	// Already absolute: unchanged.
	abs := NetId{192, 168, 0, 2, 1, 1}
	if got := abs.MakeAbsolute(system); got != abs {
		t.Errorf("MakeAbsolute absolute = %v, want unchanged", got)
	}

	// b4/b5 not both set: unchanged (not treated as relative).
	half := NetId{0, 0, 0, 0, 1, 0}
	if got := half.MakeAbsolute(system); got != half {
		t.Errorf("MakeAbsolute half = %v, want unchanged", got)
	}

	// All zero: unchanged.
	zero := NetId{}
	if got := zero.MakeAbsolute(system); got != zero {
		t.Errorf("MakeAbsolute zero = %v, want unchanged", got)
	}
}
