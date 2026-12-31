package client

import (
	"encoding/binary"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// DcStat is the dc-diag statistics table: deviation
// counters plus the ten largest positive/negative
// samples (C++ MasterDcStatAccess::Print, 96 bytes).
type DcStat struct {
	Count   uint32
	Pos     uint32
	Neg     uint32
	MaxDiff uint32
	PosArr  [10]uint32
	NegArr  [10]uint32
}

// PciScanDevice is one PCI device found by the bus scan.
type PciScanDevice struct {
	BusNumber      uint32
	SlotNumber     uint32
	BaseAddress    uint64
	BoardIrq       uint16
	PciRegViaPorts uint16
}

// ReadDcStat reads the dc-diag statistics table; an
// inactive measurement reports ads.ErrDeviceInvalidState
// from the device.
func (c *Client) ReadDcStat() (DcStat, error) {
	blob, err := c.Read(ads.IGrpMasterDcStat, 0, 96)
	if err != nil {
		return DcStat{}, err
	}
	if len(blob) != 96 {
		return DcStat{}, ads.Check(ads.ErrInvalidData.Code, "client.ReadDcStat")
	}
	var st DcStat
	st.Count = binary.LittleEndian.Uint32(blob[0:4])
	st.Pos = binary.LittleEndian.Uint32(blob[4:8])
	st.Neg = binary.LittleEndian.Uint32(blob[8:12])
	st.MaxDiff = binary.LittleEndian.Uint32(blob[12:16])
	for i := range st.PosArr {
		st.PosArr[i] = binary.LittleEndian.Uint32(blob[16+i*4 : 20+i*4])
	}
	for i := range st.NegArr {
		st.NegArr[i] = binary.LittleEndian.Uint32(blob[56+i*4 : 60+i*4])
	}
	return st, nil
}

// DcStatCommand runs one dc-diag command:
// DcStatOffClear, DcStatOffActivate or
// DcStatOffDeactivate; other offsets are rejected.
func (c *Client) DcStatCommand(offset uint32) error {
	return c.Write(ads.IGrpMasterDcStat, offset, nil)
}

// PciScan searches the PCI bus for the device identified
// by pciID (vendor/device/subVendor/subSystem packed as
// in the C++ RouterAccess::PciScan) and returns the
// matching slots.
func (c *Client) PciScan(pciID uint64) ([]PciScanDevice, error) {
	var req [8]byte
	binary.LittleEndian.PutUint16(req[0:2], uint16(pciID>>48))
	binary.LittleEndian.PutUint16(req[2:4], uint16(pciID>>32))
	binary.LittleEndian.PutUint16(req[4:6], uint16(pciID>>16))
	binary.LittleEndian.PutUint16(req[6:8], uint16(pciID))
	blob, err := c.ReadWrite(ads.IGrpRouterHardware, ads.RouterOffSearchPciBus,
		3844, req[:])
	if err != nil {
		return nil, err
	}
	if len(blob) < 4 {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.PciScan")
	}
	found := binary.LittleEndian.Uint32(blob[0:4])
	// The device may send fewer slots than it reports;
	// trust the smaller of both, like the C++ client.
	limit := min(uint32(64), found, uint32((len(blob)-4)/60))
	devices := make([]PciScanDevice, 0, limit)
	for i := uint32(0); i < limit; i++ {
		slot := blob[4+i*60 : 4+(i+1)*60]
		var d PciScanDevice
		lo := binary.LittleEndian.Uint32(slot[0:4])
		hi := binary.LittleEndian.Uint32(slot[4:8])
		d.BaseAddress = uint64(hi)<<32 | uint64(lo)
		d.BusNumber = binary.LittleEndian.Uint32(slot[48:52])
		d.SlotNumber = binary.LittleEndian.Uint32(slot[52:56])
		d.BoardIrq = binary.LittleEndian.Uint16(slot[56:58])
		d.PciRegViaPorts = binary.LittleEndian.Uint16(slot[58:60])
		devices = append(devices, d)
	}
	return devices, nil
}
