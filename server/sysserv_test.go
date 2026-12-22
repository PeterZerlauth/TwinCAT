package server

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// sysServData extracts the AdsSysServState payload from a successful READ
// response ({Result=0, ReadLength, data}), failing the test on a bad header.
func sysServData(t *testing.T, payload []byte) []byte {
	t.Helper()
	if len(payload) < 8 {
		t.Fatalf("payload = %d bytes, want >= 8", len(payload))
	}
	if got := u32At(payload, 0); got != 0 {
		t.Fatalf("result = 0x%X, want 0", got)
	}
	if readLen := u32At(payload, 4); int(readLen) != len(payload)-8 {
		t.Fatalf("ReadLength = %d, want %d", readLen, len(payload)-8)
	}
	return payload[8:]
}

// TestHandleFrameReadSysServState checks index group 240 returns the packed
// 16-byte AdsSysServState with the server's state, version and restart
// counter (a fresh server sits in CONFIG with counter 1).
func TestHandleFrameReadSysServState(t *testing.T) {
	s := testServer(t) // CONFIG(15), devState 0, restartCounter 1

	_, payload := call(t, s, ads.CmdRead, readPayload(ads.IGrpSysServState, 0, 16))
	data := sysServData(t, payload)
	if len(data) != 16 {
		t.Fatalf("state = %d bytes, want 16", len(data))
	}
	if got := u16At(data, 0); got != ads.StateConfig {
		t.Errorf("adsState = %d, want CONFIG(%d)", got, ads.StateConfig)
	}
	if got := u16At(data, 2); got != 0 {
		t.Errorf("devState = %d, want 0", got)
	}
	if got := u16At(data, 4); got != 1 {
		t.Errorf("restartIndex = %d, want 1", got)
	}
	if data[6] != defaultVersion.Version || data[7] != defaultVersion.Revision {
		t.Errorf("version/revision = %d/%d, want %d/%d",
			data[6], data[7], defaultVersion.Version, defaultVersion.Revision)
	}
	if got := u16At(data, 8); got != defaultVersion.Build {
		t.Errorf("build = %d, want %d", got, defaultVersion.Build)
	}
	if got := u16At(data, 12); got != 1<<8 {
		t.Errorf("flags = 0x%04X, want 0x0100 (restartCounter 1 in bits 8..11)", got)
	}
	if got := u16At(data, 14); got != 0 {
		t.Errorf("reserved = %d, want 0", got)
	}
}

// TestHandleFrameReadSysServStateBadOffset checks a non-zero offset is
// rejected: only the whole struct at offset 0 is served.
func TestHandleFrameReadSysServStateBadOffset(t *testing.T) {
	s := testServer(t)
	_, payload := call(t, s, ads.CmdRead, readPayload(ads.IGrpSysServState, 2, 4))
	if len(payload) != 8 {
		t.Fatalf("error payload = %d bytes, want 8", len(payload))
	}
	if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("result = 0x%X, want ErrDeviceInvalidParam 0x%X", got, ads.ErrDeviceInvalidParam.Code)
	}
}

// TestHandleFrameWriteControlReconfig drives the SysServAccess::Reconfig
// contract over the wire: WRITE_CONTROL(ADSSTATE_RECONFIG) restarts the
// device (counter bumps, state lands in CONFIG), and a devState >= 20 is
// rejected like SetState.
func TestHandleFrameWriteControlReconfig(t *testing.T) {
	s := testServer(t)

	wr := ads.WriteControlRequest{AdsState: ads.StateReconfig, DevState: 0}.Encode()
	_, payload := call(t, s, ads.CmdWriteControl, wr)
	if len(payload) != 4 || u32At(payload, 0) != 0 {
		t.Fatalf("payload = %x, want 4 zero bytes", payload)
	}
	if st := s.State(); st.AdsState != ads.StateConfig {
		t.Errorf("state after RECONFIG = %+v, want adsState CONFIG(%d)", st, ads.StateConfig)
	}

	// The restart counter is now 2 (was 1): visible in the state group.
	_, payload = call(t, s, ads.CmdRead, readPayload(ads.IGrpSysServState, 0, 16))
	data := sysServData(t, payload)
	if got := u16At(data, 12); got != 2<<8 {
		t.Errorf("flags = 0x%04X, want 0x0200 (restartCounter 2)", got)
	}
	if got := u16At(data, 4); got != 2 {
		t.Errorf("restartIndex = %d, want 2", got)
	}

	// A devState >= 20 is rejected (maxStates), so the device is untouched.
	wr = ads.WriteControlRequest{AdsState: ads.StateReconfig, DevState: 20}.Encode()
	_, payload = call(t, s, ads.CmdWriteControl, wr)
	if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("result = 0x%X, want ErrDeviceInvalidParam 0x%X", got, ads.ErrDeviceInvalidParam.Code)
	}
}

// TestServerReconfigCounterCycles checks the 4-bit restart counter cycles
// 1..15 and never reports 0 (the reference's restartCounter is "never 0 if
// supported"), and that Reconfig lands in CONFIG with the requested devState.
func TestServerReconfigCounterCycles(t *testing.T) {
	s := NewServer("TESTSERVER", 851)
	if s.restartCounter != 1 {
		t.Fatalf("initial restartCounter = %d, want 1", s.restartCounter)
	}
	for i := 1; i <= 15; i++ {
		if err := s.Reconfig(0); err != nil {
			t.Fatalf("Reconfig #%d: %v", i, err)
		}
		if s.restartCounter == 0 {
			t.Fatalf("restartCounter reported 0 after %d reconfigs", i)
		}
	}
	if s.restartCounter != 1 {
		t.Errorf("restartCounter after 15 reconfigs = %d, want 1 (cycled 1..15)", s.restartCounter)
	}
	st := s.State()
	if st.AdsState != ads.StateConfig || st.DevState != 0 {
		t.Errorf("state = %+v, want CONFIG/0", st)
	}
	if err := s.Reconfig(20); err == nil {
		t.Errorf("Reconfig(20) = nil, want ErrDeviceInvalidParam")
	}
}
