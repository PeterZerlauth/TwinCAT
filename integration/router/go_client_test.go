//go:build cxx

// End-to-end interop in the opposite direction of cpp_client_test.go:
// the Go client talks through the Go router to the C++ mock AMS server.
//
//	client (Go) -> Go router (:ephemeral) -> mock_server (C++)
//
// It exercises every command the mock supports: READ_DEVICE_INFO,
// READ_STATE, WRITE_CONTROL, READ (pattern fallback and write/read-back)
// and WRITE. Gated behind the "cxx" build tag; build the binaries first
// with integration/router/cxx/build.sh. The mock/server fixtures
// (startMock, requireBin, startRouter, parseNetID) live in
// cpp_client_test.go and router_test.go.
package integration

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// mockServerPort is the "server" port the client targets on the mock.
// The mock ignores the target port and accepts any, like the 10000
// client.cpp uses.
const mockServerPort = uint16(10000)

// TestGoClientThroughRouterToMockServer is the Go-side twin of
// TestCppClientThroughRouter: same topology, Go client instead of the
// AdsLib binary. Every mock-supported command round-trips successfully.
func TestGoClientThroughRouterToMockServer(t *testing.T) {
	mockBin := requireBin(t, "mock_server")

	mockNetID := parseNetID(t, mockNetIDStr)
	routerNetID := parseNetID(t, routerNetIDStr)

	mockAddr := startMock(t, mockBin, mockNetIDStr)
	r := startRouter(t, routerNetID)
	if err := r.AddRoute(mockNetID, mockAddr); err != nil {
		t.Fatalf("AddRoute(%s -> %s): %v", mockNetIDStr, mockAddr, err)
	}

	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("client dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(mockNetIDStr, mockServerPort); err != nil {
		t.Fatalf("client connect: %v", err)
	}

	// READ_DEVICE_INFO: the mock reports v1.1 b1000 "MockAMSserver".
	info, err := c.ReadDeviceInfo()
	if err != nil {
		t.Fatalf("ReadDeviceInfo: %v", err)
	}
	if info.Name != "MockAMSserver" || info.Version != 1 ||
		info.Revision != 1 || info.Build != 1000 {
		t.Errorf("device info = %+v, want MockAMSserver v1.1 b1000", info)
	}

	// READ_STATE: the mock always reports adsState 5 (run), devState 0.
	st, err := c.GetState()
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	if st.AdsState != ads.StateRun || st.DevState != 0 {
		t.Errorf("state = %+v, want AdsState %d (run), DevState 0",
			st, ads.StateRun)
	}

	// WRITE_CONTROL: the mock acks any state change with result 0.
	if err := c.SetState(client.State{AdsState: ads.StateRun}); err != nil {
		t.Fatalf("SetState (WRITE_CONTROL): %v", err)
	}

	// READ (pattern fallback): an offset that was never written comes
	// back as the mock's deterministic 0xA0+i pattern.
	pattern, err := c.ReadRaw(ads.IGrpSymName, 0x1234, 4)
	if err != nil {
		t.Fatalf("ReadRaw (pattern): %v", err)
	}
	want := []byte{0xA0, 0xA1, 0xA2, 0xA3}
	if !bytes.Equal(pattern, want) {
		t.Errorf("pattern read = % X, want % X", pattern, want)
	}

	// WRITE then READ back: the mock stores writes per (group, offset),
	// proving payload integrity in both directions.
	payload := []byte{0xDE, 0xAD, 0xBE, 0xEF, 0x01, 0x02, 0x03, 0x04}
	if err := c.WriteRaw(ads.IGrpSymTab, 0x1234, payload); err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	readback, err := c.ReadRaw(ads.IGrpSymTab, 0x1234, uint32(len(payload)))
	if err != nil {
		t.Fatalf("ReadRaw (read-back): %v", err)
	}
	if !bytes.Equal(readback, payload) {
		t.Errorf("read-back = % X, want % X", readback, payload)
	}
}
