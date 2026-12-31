package client

import (
	"encoding/binary"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// RTimeCpuSettings is the realtime core configuration
// (C++ RTimeCpuSettings, 32 bytes on the wire).
type RTimeCpuSettings struct {
	WinCPUs      uint32
	NonWinCPUs   uint32
	AffinityMask uint64
	RtCpus       uint32
	CpuType      uint32
	CpuFamily    uint32
	CpuFreq      uint32
}

// RTimeCpuLatency is one core's latency triple:
// current and maximum ns plus the configured limit.
type RTimeCpuLatency struct {
	Current uint32
	Maximum uint32
	Limit   uint32
}

// ReadRTimeCpuSettings reads the realtime CPU
// configuration (IGrpRTime, 32 bytes).
func (c *Client) ReadRTimeCpuSettings() (RTimeCpuSettings, error) {
	blob, err := c.Read(ads.IGrpRTime, ads.RTimeOffCpuSettings, 32)
	if err != nil {
		return RTimeCpuSettings{}, err
	}
	if len(blob) != 32 {
		return RTimeCpuSettings{},
			ads.Check(ads.ErrInvalidData.Code, "client.ReadRTimeCpuSettings")
	}
	var s RTimeCpuSettings
	s.WinCPUs = binary.LittleEndian.Uint32(blob[0:4])
	s.NonWinCPUs = binary.LittleEndian.Uint32(blob[4:8])
	s.AffinityMask = binary.LittleEndian.Uint64(blob[8:16])
	s.RtCpus = binary.LittleEndian.Uint32(blob[16:20])
	s.CpuType = binary.LittleEndian.Uint32(blob[20:24])
	s.CpuFamily = binary.LittleEndian.Uint32(blob[24:28])
	s.CpuFreq = binary.LittleEndian.Uint32(blob[28:32])
	return s, nil
}

// ReadRTimeLatency reads one core's latency triple via
// one atomic read+write; indexOffset is
// RTimeOffLatencyRead or RTimeOffLatencyReset (the
// reset zeroes the recorded maximum).
func (c *Client) ReadRTimeLatency(indexOffset, cpuID uint32) (RTimeCpuLatency, error) {
	cpu := make([]byte, 4)
	binary.LittleEndian.PutUint32(cpu, cpuID)
	blob, err := c.ReadWrite(ads.IGrpRTime, indexOffset, 12, cpu)
	if err != nil {
		return RTimeCpuLatency{}, err
	}
	if len(blob) != 12 {
		return RTimeCpuLatency{},
			ads.Check(ads.ErrInvalidData.Code, "client.ReadRTimeLatency")
	}
	var l RTimeCpuLatency
	l.Current = binary.LittleEndian.Uint32(blob[0:4])
	l.Maximum = binary.LittleEndian.Uint32(blob[4:8])
	l.Limit = binary.LittleEndian.Uint32(blob[8:12])
	return l, nil
}

// SetSharedCores limits the number of shared cores;
// 0xFFFFFFFF resets to fully shared. An unchanged
// configuration reports ads.ErrDeviceExists. The C++
// reference writes to the system-service port 10000;
// the Go client writes to its connected target.
func (c *Client) SetSharedCores(sharedCores uint32) error {
	settings, err := c.ReadRTimeCpuSettings()
	if err != nil {
		return err
	}
	const reset = 0xFFFFFFFF
	if sharedCores == reset {
		if settings.NonWinCPUs == 0 {
			return ads.Check(ads.ErrDeviceExists.Code, "client.SetSharedCores")
		}
	} else if sharedCores == settings.WinCPUs {
		return ads.Check(ads.ErrDeviceExists.Code, "client.SetSharedCores")
	}
	data := make([]byte, 4)
	binary.LittleEndian.PutUint32(data, sharedCores)
	return c.Write(ads.IGrpSysServSetNumProc, 0, data)
}
