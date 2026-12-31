package server

import (
	"encoding/binary"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TestRTimeSettingsRead decodes the 32-byte CPU settings
// block and checks every seeded field.
func TestRTimeSettingsRead(t *testing.T) {
	s := testServer(t)
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpRTime, ads.RTimeOffCpuSettings, 32))
	data := readData(t, resp)
	if len(data) != 32 {
		t.Fatalf("len = %d, want 32", len(data))
	}
	if got := binary.LittleEndian.Uint32(data[0:4]); got != 15 {
		t.Errorf("nWinCPUs = %d, want 15", got)
	}
	if got := binary.LittleEndian.Uint32(data[4:8]); got != 1 {
		t.Errorf("nNonWinCPUs = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint64(data[8:16]); got != 0xffff {
		t.Errorf("affinityMask = 0x%X, want 0xFFFF", got)
	}
	if got := binary.LittleEndian.Uint32(data[16:20]); got != 1 {
		t.Errorf("nRtCpus = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint32(data[20:24]); got != 0 {
		t.Errorf("nCpuType = %d, want 0", got)
	}
	if got := binary.LittleEndian.Uint32(data[24:28]); got != 6 {
		t.Errorf("nCpuFamily = %d, want 6", got)
	}
	if got := binary.LittleEndian.Uint32(data[28:32]); got != 2611 {
		t.Errorf("nCpuFreq = %d, want 2611", got)
	}
}

// TestRTimeSettingsBadOffset rejects any offset other
// than the CPU-settings offset.
func TestRTimeSettingsBadOffset(t *testing.T) {
	s := testServer(t)
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpRTime, 0x5, 32))
	if code := u32At(resp, 0); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("code = 0x%04X, want 0x%04X", code, ads.ErrDeviceInvalidParam.Code)
	}
}

// TestRTimeLatencyRead checks the per-core latency triple
// for CPU 3 (synthetic seed: 800+50*id, 1200+50*id).
func TestRTimeLatencyRead(t *testing.T) {
	s := testServer(t)
	cpu := make([]byte, 4)
	binary.LittleEndian.PutUint32(cpu, 3)
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRTime, ads.RTimeOffLatencyRead, 12, cpu...))
	data := readData(t, resp)
	if len(data) != 12 {
		t.Fatalf("len = %d, want 12", len(data))
	}
	if got := binary.LittleEndian.Uint32(data[0:4]); got != 950 {
		t.Errorf("current = %d, want 950", got)
	}
	if got := binary.LittleEndian.Uint32(data[4:8]); got != 1350 {
		t.Errorf("maximum = %d, want 1350", got)
	}
	if got := binary.LittleEndian.Uint32(data[8:12]); got != 100000 {
		t.Errorf("limit = %d, want 100000", got)
	}
}

// TestRTimeLatencyReset checks that the reset offset
// zeroes the maximum only, and that the change persists.
func TestRTimeLatencyReset(t *testing.T) {
	s := testServer(t)
	cpu := make([]byte, 4)
	binary.LittleEndian.PutUint32(cpu, 3)
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRTime, ads.RTimeOffLatencyReset, 12, cpu...))
	data := readData(t, resp)
	if got := binary.LittleEndian.Uint32(data[4:8]); got != 0 {
		t.Errorf("maximum after reset = %d, want 0", got)
	}
	if got := binary.LittleEndian.Uint32(data[0:4]); got != 950 {
		t.Errorf("current after reset = %d, want 950 (unchanged)", got)
	}
	// A follow-up read reports the reset maximum.
	_, resp = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRTime, ads.RTimeOffLatencyRead, 12, cpu...))
	data = readData(t, resp)
	if got := binary.LittleEndian.Uint32(data[4:8]); got != 0 {
		t.Errorf("maximum on re-read = %d, want 0", got)
	}
	// Other cores keep their own state.
	other := make([]byte, 4)
	binary.LittleEndian.PutUint32(other, 4)
	_, resp = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRTime, ads.RTimeOffLatencyRead, 12, other...))
	data = readData(t, resp)
	if got := binary.LittleEndian.Uint32(data[4:8]); got != 1400 {
		t.Errorf("core 4 maximum = %d, want 1400 (untouched)", got)
	}
}

// TestRTimeLatencyBadCpuId rejects CPU ids >= 64 and
// write data that is not exactly 4 bytes.
func TestRTimeLatencyBadCpuId(t *testing.T) {
	s := testServer(t)
	big := make([]byte, 4)
	binary.LittleEndian.PutUint32(big, 64)
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRTime, ads.RTimeOffLatencyRead, 12, big...))
	if code := u32At(resp, 0); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("cpuId 64: code = 0x%04X, want 0x%04X",
			code, ads.ErrDeviceInvalidParam.Code)
	}
	_, resp = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRTime, ads.RTimeOffLatencyRead, 12, 1, 2))
	if code := u32At(resp, 0); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("short write data: code = 0x%04X, want 0x%04X",
			code, ads.ErrDeviceInvalidParam.Code)
	}
}

// TestRTimeReadWriteBadOffset rejects read/write offsets
// other than the two latency offsets.
func TestRTimeReadWriteBadOffset(t *testing.T) {
	s := testServer(t)
	cpu := make([]byte, 4)
	binary.LittleEndian.PutUint32(cpu, 0)
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRTime, 0x9, 12, cpu...))
	if code := u32At(resp, 0); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("code = 0x%04X, want 0x%04X", code, ads.ErrDeviceInvalidParam.Code)
	}
}
