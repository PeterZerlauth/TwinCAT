package ads

import (
	"bytes"
	"testing"
)

// TestPortConnectRequest pins the 8-byte handshake.
func TestPortConnectRequest(t *testing.T) {
	req := EncodePortConnectRequest()
	want := []byte{0x00, 0x10, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(req, want) {
		t.Fatalf("EncodePortConnectRequest = % X, want % X", req, want)
	}

	if !IsPortConnectRequest(req[:6]) {
		t.Error("IsPortConnectRequest(request[:6]) = false, want true")
	}
	if !IsPortConnectRequest(req[:2]) {
		t.Error("IsPortConnectRequest(request[:2]) = false, want true")
	}
	// AoE frames carry reserved 0x0000 up front.
	if IsPortConnectRequest([]byte{0x00, 0x00, 0x20, 0x00, 0x00, 0x00}) {
		t.Error("IsPortConnectRequest(zero-reserved frame) = true, want false")
	}
	if IsPortConnectRequest([]byte{0x00}) {
		t.Error("IsPortConnectRequest(short) = true, want false")
	}
}

// PortConnect response round-trips NetId and port.
func TestPortConnectResponseRoundTrip(t *testing.T) {
	netId := NetId{192, 168, 56, 1, 1, 1}
	resp := EncodePortConnectResponse(netId, 32829)
	if len(resp) != PortConnectResponseSize {
		t.Fatalf("response length = %d, want %d", len(resp), PortConnectResponseSize)
	}

	gotNetId, gotPort, err := ParsePortConnectResponse(resp)
	if err != nil || gotNetId != netId || gotPort != 32829 {
		t.Fatalf("round-trip = %v, %d, %v", gotNetId, gotPort, err)
	}

	if _, _, err := ParsePortConnectResponse(resp[:13]); err == nil {
		t.Error("ParsePortConnectResponse(short) = nil error, want error")
	}
	bad := append([]byte(nil), resp...)
	bad[1] = 0x00 // break the magic (0x1000 LE = 00 10)
	if _, _, err := ParsePortConnectResponse(bad); err == nil {
		t.Error("ParsePortConnectResponse(bad magic) = nil error, want error")
	}
}
