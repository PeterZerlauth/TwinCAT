package client

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// RTime tests on the fake router: wire shapes mirror the
// C++ RTimeAccess (IGrpRTime, settings offset 0xd).

// rwDataPayload builds a CmdReadWrite response payload
// with an explicit Result and read-back data.
func rwDataPayload(result uint32, data []byte) []byte {
	p := make([]byte, 8, 8+len(data))
	binary.LittleEndian.PutUint32(p[0:4], result)
	binary.LittleEndian.PutUint32(p[4:8], uint32(len(data)))
	return append(p, data...)
}

// rtimeSettingsBlob hand-builds the 32-byte wire image
// of RTimeCpuSettings.
func rtimeSettingsBlob(win, nonWin uint32, affinity uint64,
	rtCpus, cpuType, cpuFamily, cpuFreq uint32) []byte {
	b := make([]byte, 32)
	binary.LittleEndian.PutUint32(b[0:4], win)
	binary.LittleEndian.PutUint32(b[4:8], nonWin)
	binary.LittleEndian.PutUint64(b[8:16], affinity)
	binary.LittleEndian.PutUint32(b[16:20], rtCpus)
	binary.LittleEndian.PutUint32(b[20:24], cpuType)
	binary.LittleEndian.PutUint32(b[24:28], cpuFamily)
	binary.LittleEndian.PutUint32(b[28:32], cpuFreq)
	return b
}

// TestReadRTimeCpuSettings checks the 32-byte settings
// read and its exact-size requirement.
func TestReadRTimeCpuSettings(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, offset, size, _ := parseReadReq(t, payload)
		if group != ads.IGrpRTime || offset != ads.RTimeOffCpuSettings || size != 32 {
			t.Errorf("read req = group %#x offset %#x size %d, want group %#x offset %#x size 32",
				group, offset, size, ads.IGrpRTime, ads.RTimeOffCpuSettings)
		}
		return &fakeResp{payload: readDataPayload(
			rtimeSettingsBlob(15, 1, 0xffff, 1, 0, 6, 2611))}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	s, err := c.ReadRTimeCpuSettings()
	if err != nil {
		t.Fatalf("ReadRTimeCpuSettings: %v", err)
	}
	want := RTimeCpuSettings{WinCPUs: 15, NonWinCPUs: 1, AffinityMask: 0xffff,
		RtCpus: 1, CpuType: 0, CpuFamily: 6, CpuFreq: 2611}
	if s != want {
		t.Errorf("settings = %+v, want %+v", s, want)
	}
}

// TestReadRTimeCpuSettingsShort: a short settings read
// reports ErrInvalidData, like the C++ bytesRead check.
func TestReadRTimeCpuSettingsShort(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		return &fakeResp{payload: readDataPayload(make([]byte, 16))}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ReadRTimeCpuSettings(); !errors.Is(err, ads.ErrInvalidData) {
		t.Errorf("err = %v, want ErrInvalidData", err)
	}
}

// TestReadRTimeCpuSettingsDeviceError: device errors
// propagate unchanged.
func TestReadRTimeCpuSettingsDeviceError(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		return &fakeResp{payload: failedReadPayload(ads.ErrInvalidGroup.Code)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ReadRTimeCpuSettings(); !errors.Is(err, ads.ErrInvalidGroup) {
		t.Errorf("err = %v, want ErrInvalidGroup", err)
	}
}

// TestReadRTimeLatency checks the atomic read+write: the
// CPU id rides as 4-byte write data, 12 bytes come back.
func TestReadRTimeLatency(t *testing.T) {
	for _, offset := range []uint32{ads.RTimeOffLatencyRead, ads.RTimeOffLatencyReset} {
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			if hdr.CmdId != ads.CmdReadWrite {
				return nil
			}
			group, off, readSize, writeSize, writeData := parseReadWriteReq(t, payload)
			if group != ads.IGrpRTime || off != offset || readSize != 12 || writeSize != 4 {
				t.Errorf("rw req = group %#x offset %#x read %d write %d, "+
					"want group %#x offset %#x read 12 write 4",
					group, off, readSize, writeSize, ads.IGrpRTime, offset)
			}
			if got := binary.LittleEndian.Uint32(writeData); got != 3 {
				t.Errorf("write data = %d, want cpu id 3", got)
			}
			lat := make([]byte, 12)
			binary.LittleEndian.PutUint32(lat[0:4], 800)
			binary.LittleEndian.PutUint32(lat[4:8], 1200)
			binary.LittleEndian.PutUint32(lat[8:12], 100000)
			return &fakeResp{payload: rwDataPayload(0, lat)}
		})
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		l, err := c.ReadRTimeLatency(offset, 3)
		if err != nil {
			t.Fatalf("ReadRTimeLatency(%#x): %v", offset, err)
		}
		if l != (RTimeCpuLatency{Current: 800, Maximum: 1200, Limit: 100000}) {
			t.Errorf("latency = %+v, want {800 1200 100000}", l)
		}
	}
}

// TestReadRTimeLatencyShort: a short latency read reports
// ErrInvalidData.
func TestReadRTimeLatencyShort(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		return &fakeResp{payload: rwDataPayload(0, make([]byte, 8))}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ReadRTimeLatency(ads.RTimeOffLatencyRead, 0); !errors.Is(err, ads.ErrInvalidData) {
		t.Errorf("err = %v, want ErrInvalidData", err)
	}
}

// TestSetSharedCores covers the EXISTS guards and the
// successful write to SYSTEMSERVICE_SETNUMPROC.
func TestSetSharedCores(t *testing.T) {
	tests := []struct {
		name       string
		settings   []byte
		shared     uint32
		wantErr    error
		wantWrite  bool
		wantShared uint32
	}{
		{
			name:     "unchanged win cores",
			settings: rtimeSettingsBlob(15, 1, 0xffff, 1, 0, 6, 2611),
			shared:   15,
			wantErr:  ads.ErrDeviceExists,
		},
		{
			name:     "reset already shared",
			settings: rtimeSettingsBlob(16, 0, 0xffff, 1, 0, 6, 2611),
			shared:   0xFFFFFFFF,
			wantErr:  ads.ErrDeviceExists,
		},
		{
			name:       "limit shared cores",
			settings:   rtimeSettingsBlob(15, 1, 0xffff, 1, 0, 6, 2611),
			shared:     8,
			wantWrite:  true,
			wantShared: 8,
		},
		{
			name:       "reset to fully shared",
			settings:   rtimeSettingsBlob(15, 1, 0xffff, 1, 0, 6, 2611),
			shared:     0xFFFFFFFF,
			wantWrite:  true,
			wantShared: 0xFFFFFFFF,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var writes int
			c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
				switch hdr.CmdId {
				case ads.CmdRead:
					return &fakeResp{payload: readDataPayload(tc.settings)}
				case ads.CmdWrite:
					writes++
					if len(payload) != 12+4 {
						t.Fatalf("write payload = %d bytes, want 16", len(payload))
					}
					group := binary.LittleEndian.Uint32(payload[0:4])
					offset := binary.LittleEndian.Uint32(payload[4:8])
					size := binary.LittleEndian.Uint32(payload[8:12])
					if group != ads.IGrpSysServSetNumProc || offset != 0 || size != 4 {
						t.Errorf("write req = group %d offset %d size %d, want group %d offset 0 size 4",
							group, offset, size, ads.IGrpSysServSetNumProc)
					}
					if got := binary.LittleEndian.Uint32(payload[12:16]); got != tc.wantShared {
						t.Errorf("shared cores = %d, want %d", got, tc.wantShared)
					}
					return &fakeResp{payload: resultPayload(0)}
				}
				return nil
			})
			if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
				t.Fatalf("Connect: %v", err)
			}
			err := c.SetSharedCores(tc.shared)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if writes != 0 {
					t.Errorf("writes = %d, want 0 (EXISTS before the write)", writes)
				}
				return
			}
			if err != nil {
				t.Fatalf("SetSharedCores: %v", err)
			}
			if writes != 1 {
				t.Errorf("writes = %d, want 1", writes)
			}
		})
	}
}

// TestSetSharedCoresWriteReject: a device rejection of
// the SETNUMPROC write propagates.
func TestSetSharedCoresWriteReject(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(
				rtimeSettingsBlob(15, 1, 0xffff, 1, 0, 6, 2611))}
		case ads.CmdWrite:
			return &fakeResp{payload: resultPayload(ads.ErrDeviceInvalidParam.Code)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := c.SetSharedCores(8); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("err = %v, want ErrDeviceInvalidParam", err)
	}
}
