package ads_test

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// TestPortConnectRequest pins the 8-byte handshake.
func TestPortConnectRequest(t *testing.T) {
	req := ads.EncodePortConnectRequest()
	want := []byte{0x00, 0x10, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(req, want) {
		t.Fatalf("ads.EncodePortConnectRequest = % X, want % X", req, want)
	}

	if !ads.IsPortConnectRequest(req[:6]) {
		t.Error("ads.IsPortConnectRequest(request[:6]) = false, want true")
	}
	if !ads.IsPortConnectRequest(req[:2]) {
		t.Error("ads.IsPortConnectRequest(request[:2]) = false, want true")
	}
	// AoE frames carry reserved 0x0000 up front.
	if ads.IsPortConnectRequest([]byte{0x00, 0x00, 0x20, 0x00, 0x00, 0x00}) {
		t.Error("ads.IsPortConnectRequest(zero-reserved frame) = true, want false")
	}
	if ads.IsPortConnectRequest([]byte{0x00}) {
		t.Error("ads.IsPortConnectRequest(short) = true, want false")
	}
}

// PortConnect response round-trips ads.NetId and port.
func TestPortConnectResponseRoundTrip(t *testing.T) {
	netId := ads.NetId{192, 168, 56, 1, 1, 1}
	resp := ads.EncodePortConnectResponse(netId, 32829)
	if len(resp) != ads.PortConnectResponseSize {
		t.Fatalf("response length = %d, want %d", len(resp), ads.PortConnectResponseSize)
	}

	gotNetId, gotPort, err := ads.ParsePortConnectResponse(resp)
	if err != nil || gotNetId != netId || gotPort != 32829 {
		t.Fatalf("round-trip = %v, %d, %v", gotNetId, gotPort, err)
	}

	if _, _, err := ads.ParsePortConnectResponse(resp[:13]); err == nil {
		t.Error("ads.ParsePortConnectResponse(short) = nil error, want error")
	}
	bad := append([]byte(nil), resp...)
	bad[1] = 0x00 // break the magic (0x1000 LE = 00 10)
	if _, _, err := ads.ParsePortConnectResponse(bad); err == nil {
		t.Error("ads.ParsePortConnectResponse(bad magic) = nil error, want error")
	}
}
