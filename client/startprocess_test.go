package client

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// parseWriteReq splits a CmdWrite request payload into its header fields
// and write data (the 12-byte AoERequestHeader plus the tail).
func parseWriteReq(t *testing.T, payload []byte) (group, offset, size uint32, data []byte) {
	t.Helper()
	if len(payload) < 12 {
		t.Fatalf("write request too short: %d < 12", len(payload))
	}
	group = binary.LittleEndian.Uint32(payload[0:4])
	offset = binary.LittleEndian.Uint32(payload[4:8])
	size = binary.LittleEndian.Uint32(payload[8:12])
	if uint32(len(payload)-12) != size {
		t.Fatalf("write request size = %d, tail = %d bytes", size, len(payload)-12)
	}
	return group, offset, size, payload[12:]
}

// TestStartProcessWire pins the STARTPROCESS request shape: CmdWrite on
// group 500, the ads.StartProcessRequest image as write data, and the
// hidden option in IOffset bit 16 (adstool's --hidden packing). Server
// errors surface as *ads.Error.
func TestStartProcessWire(t *testing.T) {
	var reqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdWrite {
			t.Errorf("cmd = 0x%X, want CmdWrite 0x03", hdr.CmdId)
			return &fakeResp{payload: resultPayload(ads.ErrInvalidGroup.Code)}
		}
		reqs++
		group, offset, _, data := parseWriteReq(t, payload)
		if group != ads.IGrpSysServStartProcess {
			t.Errorf("group = 0x%X, want 500", group)
		}
		want := ads.StartProcessRequest{
			Application: "/usr/bin/ls",
			Directory:   "/var/log",
			Commandline: "-l --all",
		}
		if string(data) != string(want.Encode()) {
			t.Errorf("write data = % x, want % x", data, want.Encode())
		}
		if reqs == 1 {
			if offset != 0 {
				t.Errorf("offset = %d, want 0 (visible)", offset)
			}
			return &fakeResp{payload: resultPayload(ads.ErrServiceNotSupported.Code)}
		}
		if offset != 1<<ads.StartProcessHiddenShift {
			t.Errorf("offset = %d, want hidden bit 16", offset)
		}
		return &fakeResp{payload: resultPayload(0)}
	})

	err := c.StartProcess("/usr/bin/ls", "/var/log", "-l --all", false)
	var adsErr *ads.Error
	if !errors.As(err, &adsErr) || adsErr.Code != ads.ErrServiceNotSupported.Code {
		t.Errorf("StartProcess error = %v, want ErrServiceNotSupported", err)
	}
	if err := c.StartProcess("/usr/bin/ls", "/var/log", "-l --all", true); err != nil {
		t.Errorf("hidden StartProcess: %v", err)
	}
	if reqs != 2 {
		t.Errorf("requests = %d, want 2", reqs)
	}
}

// TestSetNumProcWire pins the SETNUMPROC request shape: CmdWrite on group
// 1200, offset 0, the count as 4-byte little-endian write data — the exact
// request RTimeAccess::SetSharedCores sends (RTimeAccess.cpp:87).
func TestSetNumProcWire(t *testing.T) {
	var reqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdWrite {
			t.Errorf("cmd = 0x%X, want CmdWrite 0x03", hdr.CmdId)
			return &fakeResp{payload: resultPayload(ads.ErrInvalidGroup.Code)}
		}
		reqs++
		group, offset, _, data := parseWriteReq(t, payload)
		if group != ads.IGrpSysServSetNumProc {
			t.Errorf("group = 0x%X, want 1200", group)
		}
		if offset != 0 {
			t.Errorf("offset = %d, want 0", offset)
		}
		want := make([]byte, 4)
		binary.LittleEndian.PutUint32(want, 0xFFFFFFFF)
		if string(data) != string(want) {
			t.Errorf("write data = % x, want % x", data, want)
		}
		return &fakeResp{payload: resultPayload(0)}
	})
	if err := c.SetNumProc(0xFFFFFFFF); err != nil {
		t.Errorf("SetNumProc: %v", err)
	}
	if reqs != 1 {
		t.Errorf("requests = %d, want 1", reqs)
	}
}
