package server

// Tier C unit tests: the synthetic index groups (dc-diag,
// EtherCAT, PCI scan, reserved) answer with zero-filled
// data and no-op writes. Wire shapes pinned from the
// vendored AdsLib (internal/third_party/ADS).

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// allZero reports whether b holds only zero bytes.
func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// reservedTestGroups lists the reserved groups under test.
var reservedTestGroups = []uint32{
	ads.IGrpReserved4020, ads.IGrpReserved4030, ads.IGrpReserved4040,
	ads.IGrpSymTab, ads.IGrpSymName, ads.IGrpSymVal,
	ads.IGrpReservedF010, ads.IGrpReservedF020, ads.IGrpReservedF021,
	ads.IGrpReservedF030, ads.IGrpReservedF031, ads.IGrpReservedF040,
	ads.IGrpReservedF050,
}

// TestTierCDcDiagRead: dc-diag reads return zero-filled
// bytes — the 96-byte print stat table among them.
func TestTierCDcDiagRead(t *testing.T) {
	s := testServer(t)

	// The print shape: 96 zero bytes at offset 0.
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpMasterDcStat, 0, 96))
	data := readData(t, resp)
	if len(data) != 96 || !allZero(data) {
		t.Errorf("dc-diag print read = %d bytes % X, want 96 zeros",
			len(data), data)
	}

	// Any size/offset reads as zeros too.
	_, resp = call(t, s, ads.CmdRead, readPayload(ads.IGrpMasterDcStat, 4, 4))
	data = readData(t, resp)
	if len(data) != 4 || !allZero(data) {
		t.Errorf("dc-diag short read = % X, want 4 zeros", data)
	}
}

// TestTierCDcDiagWrite: the three command offsets succeed
// with zero-size writes; any other offset is refused.
func TestTierCDcDiagWrite(t *testing.T) {
	s := testServer(t)

	offsets := []uint32{
		ads.DcStatOffClear, ads.DcStatOffActivate, ads.DcStatOffDeactivate,
	}
	for _, off := range offsets {
		_, resp := call(t, s, ads.CmdWrite, readPayload(ads.IGrpMasterDcStat, off, 0))
		if code := u32At(resp, 0); code != 0 {
			t.Errorf("dc-diag write offset 0x%X = 0x%X, want 0", off, code)
		}
	}

	_, resp := call(t, s, ads.CmdWrite, readPayload(ads.IGrpMasterDcStat, 3, 0))
	if code := u32At(resp, 0); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("dc-diag write offset 3 = 0x%X, want 0x%X",
			code, ads.ErrDeviceInvalidParam.Code)
	}
}

// TestTierCEcatRead: the EtherCAT groups read as zeros, so
// a zero master/slave count ends both lists cleanly. They
// have no write shape.
func TestTierCEcatRead(t *testing.T) {
	s := testServer(t)

	groups := []uint32{
		ads.IGrpIoDeviceState, ads.IGrpEcatCountSlave,
		ads.IGrpEcatSlaveAddresses, ads.IGrpEcatSlaveStateMachine,
	}
	for _, g := range groups {
		_, resp := call(t, s, ads.CmdRead, readPayload(g, 0, 4))
		data := readData(t, resp)
		if !allZero(data) {
			t.Errorf("ecat group 0x%X read = % X, want zeros", g, data)
		}
	}

	// The master-count shape: 4 zero bytes at 0x5000/0x2.
	_, resp := call(t, s, ads.CmdRead,
		readPayload(ads.IGrpIoDeviceState, ads.IoDevOffReadCount, 4))
	data := readData(t, resp)
	if len(data) != 4 || u32At(data, 0) != 0 {
		t.Errorf("device count read = % X, want 4 zero bytes", data)
	}

	// EtherCAT groups stay write-less (0x702).
	_, resp = call(t, s, ads.CmdWrite, readPayload(ads.IGrpEcatCountSlave, 0, 0))
	if code := u32At(resp, 0); code != ads.ErrInvalidGroup.Code {
		t.Errorf("ecat write = 0x%X, want 0x%X", code, ads.ErrInvalidGroup.Code)
	}
}

// TestTierCPciScan: the PCI bus scan returns a zero
// SearchPciBusResNew (no devices found). Only the
// SEARCHPCIBUS offset and only READ_WRITE are served.
func TestTierCPciScan(t *testing.T) {
	s := testServer(t)

	// 3844 = sizeof(SearchPciBusResNew): leFound + 64 slots.
	writeData := make([]byte, 16) // SearchPciBusReq: the PCI ID
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRouterHardware, ads.RouterOffSearchPciBus, 3844, writeData...))
	data := readData(t, resp)
	if len(data) != 3844 || !allZero(data) {
		t.Errorf("pci scan = %d bytes, want 3844 zeros", len(data))
	}

	// Another offset is refused.
	_, resp = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRouterHardware, ads.RouterOffSearchPciBus+1, 4))
	if code := u32At(resp, 0); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("pci scan offset 0x%X = 0x%X, want 0x%X",
			ads.RouterOffSearchPciBus+1, code, ads.ErrDeviceInvalidParam.Code)
	}

	// Plain reads on the group stay unimplemented (0x702).
	_, resp = call(t, s, ads.CmdRead, readPayload(ads.IGrpRouterHardware, 0, 4))
	if code := u32At(resp, 0); code != ads.ErrInvalidGroup.Code {
		t.Errorf("router hardware read = 0x%X, want 0x%X",
			code, ads.ErrInvalidGroup.Code)
	}
}

// TestTierCReservedGroups: every reserved group reads as
// zero-filled bytes of the requested size and accepts
// writes as no-ops.
func TestTierCReservedGroups(t *testing.T) {
	s := testServer(t)

	for _, g := range reservedTestGroups {
		// Read: zero-filled bytes, any offset.
		_, resp := call(t, s, ads.CmdRead, readPayload(g, 0x10, 8))
		data := readData(t, resp)
		if len(data) != 8 || !allZero(data) {
			t.Errorf("reserved 0x%X read = % X, want 8 zeros", g, data)
		}

		// Write: success without effect.
		_, resp = call(t, s, ads.CmdWrite, readPayload(g, 0, 2, 0xAA, 0xBB))
		if code := u32At(resp, 0); code != 0 {
			t.Errorf("reserved 0x%X write = 0x%X, want 0", g, code)
		}

		// READ_WRITE: zeros back, write data ignored.
		_, resp = call(t, s, ads.CmdReadWrite, rwPayload(g, 0, 8, 0xAA))
		data = readData(t, resp)
		if len(data) != 8 || !allZero(data) {
			t.Errorf("reserved 0x%X read/write = % X, want 8 zeros", g, data)
		}
	}
}
