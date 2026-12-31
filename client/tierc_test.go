package client

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Tier C tests on the fake router: dc-diag (0x2F) and
// the PCI bus scan (router hardware group 0x5).

// parseWriteReq parses a WriteRequest payload header.
func parseWriteReq(t *testing.T, payload []byte) (group, offset, size uint32, data []byte) {
	t.Helper()
	if len(payload) < 12 {
		t.Fatalf("write request too short: %d", len(payload))
	}
	group = binary.LittleEndian.Uint32(payload[0:4])
	offset = binary.LittleEndian.Uint32(payload[4:8])
	size = binary.LittleEndian.Uint32(payload[8:12])
	return group, offset, size, payload[12:]
}

// dcStatBlob hand-builds the 96-byte dc-diag statistics
// table with recognisable values.
func dcStatBlob() []byte {
	b := make([]byte, 96)
	binary.LittleEndian.PutUint32(b[0:4], 10)    // count
	binary.LittleEndian.PutUint32(b[4:8], 5)     // pos
	binary.LittleEndian.PutUint32(b[8:12], 3)    // neg
	binary.LittleEndian.PutUint32(b[12:16], 999) // maxDiff
	binary.LittleEndian.PutUint32(b[16:20], 111) // posArr[0]
	binary.LittleEndian.PutUint32(b[56:60], 222) // negArr[0]
	return b
}

// TestReadDcStat decodes the 96-byte statistics table.
func TestReadDcStat(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, offset, size, _ := parseReadReq(t, payload)
		if group != ads.IGrpMasterDcStat || offset != 0 || size != 96 {
			t.Errorf("read req = group %#x offset %d size %d, want group %#x offset 0 size 96",
				group, offset, size, ads.IGrpMasterDcStat)
		}
		return &fakeResp{payload: readDataPayload(dcStatBlob())}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	st, err := c.ReadDcStat()
	if err != nil {
		t.Fatalf("ReadDcStat: %v", err)
	}
	if st.Count != 10 || st.Pos != 5 || st.Neg != 3 || st.MaxDiff != 999 {
		t.Errorf("stat = %+v, want {10 5 3 999 ...}", st)
	}
	if st.PosArr[0] != 111 || st.NegArr[0] != 222 {
		t.Errorf("stat arrays = %d/%d, want 111/222", st.PosArr[0], st.NegArr[0])
	}
}

// TestReadDcStatShort: a short statistics read reports
// ErrInvalidData.
func TestReadDcStatShort(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		return &fakeResp{payload: readDataPayload(make([]byte, 16))}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ReadDcStat(); !errors.Is(err, ads.ErrInvalidData) {
		t.Errorf("err = %v, want ErrInvalidData", err)
	}
}

// TestReadDcStatInvalidState: the device hint for an
// inactive measurement propagates.
func TestReadDcStatInvalidState(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		return &fakeResp{payload: failedReadPayload(ads.ErrDeviceInvalidState.Code)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ReadDcStat(); !errors.Is(err, ads.ErrDeviceInvalidState) {
		t.Errorf("err = %v, want ErrDeviceInvalidState", err)
	}
}

// TestDcStatCommand checks the zero-data command write
// and its offset passthrough.
func TestDcStatCommand(t *testing.T) {
	offsets := []uint32{ads.DcStatOffClear, ads.DcStatOffActivate, ads.DcStatOffDeactivate}
	for _, offset := range offsets {
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			if hdr.CmdId != ads.CmdWrite {
				return nil
			}
			group, off, size, data := parseWriteReq(t, payload)
			if group != ads.IGrpMasterDcStat || off != offset || size != 0 || len(data) != 0 {
				t.Errorf("write req = group %#x offset %d size %d data %d, "+
					"want group %#x offset %d size 0",
					group, off, size, len(data), ads.IGrpMasterDcStat, offset)
			}
			return &fakeResp{payload: resultPayload(0)}
		})
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		if err := c.DcStatCommand(offset); err != nil {
			t.Fatalf("DcStatCommand(%d): %v", offset, err)
		}
	}
}

// TestDcStatCommandReject: an invalid command offset is
// rejected by the device.
func TestDcStatCommandReject(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdWrite {
			return nil
		}
		return &fakeResp{payload: resultPayload(ads.ErrDeviceInvalidParam.Code)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := c.DcStatCommand(7); !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Errorf("err = %v, want ErrDeviceInvalidParam", err)
	}
}

// pciSlotBlob hand-builds one 60-byte SearchPciSlotResNew.
func pciSlotBlob(bus, slot, baseLo, baseHi uint32, irq, ports uint16) []byte {
	b := make([]byte, 60)
	binary.LittleEndian.PutUint32(b[0:4], baseLo) // baseAddresses[0]
	binary.LittleEndian.PutUint32(b[4:8], baseHi) // baseAddresses[1]
	binary.LittleEndian.PutUint32(b[48:52], bus)
	binary.LittleEndian.PutUint32(b[52:56], slot)
	binary.LittleEndian.PutUint16(b[56:58], irq)
	binary.LittleEndian.PutUint16(b[58:60], ports)
	return b
}

// TestPciScan decodes two reported slots and checks the
// request encoding.
func TestPciScan(t *testing.T) {
	const pciID = 0x1234567890ABCDEF
	blob := make([]byte, 4, 3844)
	binary.LittleEndian.PutUint32(blob, 2) // found
	blob = append(blob, pciSlotBlob(1, 2, 0xD000, 0, 11, 0)...)
	blob = append(blob, pciSlotBlob(3, 0, 0xB000, 0x10, 0, 1)...)
	for len(blob) < 3844 {
		blob = append(blob, 0)
	}
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		group, offset, readSize, writeSize, writeData := parseReadWriteReq(t, payload)
		if group != ads.IGrpRouterHardware || offset != ads.RouterOffSearchPciBus ||
			readSize != 3844 || writeSize != 8 || len(writeData) != 8 {
			t.Errorf("rw req = group %#x offset %#x read %d write %d, "+
				"want group %#x offset %#x read 3844 write 8",
				group, offset, readSize, writeSize, ads.IGrpRouterHardware, ads.RouterOffSearchPciBus)
		}
		if got := binary.LittleEndian.Uint16(writeData[0:2]); got != 0x1234 {
			t.Errorf("vendor id = %#x, want 0x1234", got)
		}
		if got := binary.LittleEndian.Uint16(writeData[6:8]); got != 0xCDEF {
			t.Errorf("subsystem id = %#x, want 0xCDEF", got)
		}
		return &fakeResp{payload: rwDataPayload(0, blob)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	devices, err := c.PciScan(pciID)
	if err != nil {
		t.Fatalf("PciScan: %v", err)
	}
	if len(devices) != 2 {
		t.Fatalf("len(devices) = %d, want 2", len(devices))
	}
	d0, d1 := devices[0], devices[1]
	if d0.BusNumber != 1 || d0.SlotNumber != 2 || d0.BaseAddress != 0xD000 || d0.BoardIrq != 11 {
		t.Errorf("device[0] = %+v", d0)
	}
	if d1.BaseAddress != 0x100000B000 || d1.PciRegViaPorts != 1 {
		t.Errorf("device[1] = %+v", d1)
	}
}

// TestPciScanTruncated: a device reporting more slots
// than it sends yields only the received ones.
func TestPciScanTruncated(t *testing.T) {
	blob := make([]byte, 4, 4+60)
	binary.LittleEndian.PutUint32(blob, 5) // found, but only one slot follows
	blob = append(blob, pciSlotBlob(0, 7, 0x1000, 0, 0, 0)...)
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		return &fakeResp{payload: rwDataPayload(0, blob)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	devices, err := c.PciScan(0)
	if err != nil {
		t.Fatalf("PciScan: %v", err)
	}
	if len(devices) != 1 {
		t.Fatalf("len(devices) = %d, want 1 (the received slot)", len(devices))
	}
	if devices[0].SlotNumber != 7 {
		t.Errorf("SlotNumber = %d, want 7", devices[0].SlotNumber)
	}
}

// TestPciScanShort: a response without the found field
// reports ErrInvalidData.
func TestPciScanShort(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		return &fakeResp{payload: rwDataPayload(0, make([]byte, 2))}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.PciScan(0); !errors.Is(err, ads.ErrInvalidData) {
		t.Errorf("err = %v, want ErrInvalidData", err)
	}
}
