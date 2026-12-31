package server

import (
	"encoding/binary"
	"fmt"
	"sync"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// rtimeLatency is one core's latency triple: current
// and maximum nanoseconds plus the configured limit.
type rtimeLatency struct {
	current uint32
	maximum uint32
	limit   uint32
}

// rtimeService holds the synthetic RTime CPU state. It
// mirrors a 16-core dev machine: 15 Windows cores plus
// 1 realtime core. Latency values are synthetic.
type rtimeService struct {
	mu        sync.Mutex
	winCPUs   uint32
	nonWinCPU uint32
	affinity  uint64
	rtCpus    uint32
	cpuType   uint32
	cpuFamily uint32
	cpuFreq   uint32
	latency   []rtimeLatency // per core, indexed by CPU id
}

// newRTimeService seeds the RTime view.
func newRTimeService() *rtimeService {
	r := &rtimeService{
		winCPUs:   15,
		nonWinCPU: 1,
		affinity:  0xffff,
		rtCpus:    1,
		cpuType:   0,
		cpuFamily: 6,
		cpuFreq:   2611,
	}
	r.latency = make([]rtimeLatency, 64)
	for i := range r.latency {
		r.latency[i] = rtimeLatency{
			current: uint32(800 + i*50),
			maximum: uint32(1200 + i*50),
			limit:   100000,
		}
	}
	return r
}

// settings encodes the 32-byte RTimeCpuSettings struct.
// Caller holds mu.
func (r *rtimeService) settings() []byte {
	b := make([]byte, 32)
	binary.LittleEndian.PutUint32(b[0:4], r.winCPUs)
	binary.LittleEndian.PutUint32(b[4:8], r.nonWinCPU)
	binary.LittleEndian.PutUint64(b[8:16], r.affinity)
	binary.LittleEndian.PutUint32(b[16:20], r.rtCpus)
	binary.LittleEndian.PutUint32(b[20:24], r.cpuType)
	binary.LittleEndian.PutUint32(b[24:28], r.cpuFamily)
	binary.LittleEndian.PutUint32(b[28:32], r.cpuFreq)
	return b
}

// rtimeRead serves the RTime index group reads; only the
// CPU-settings offset (0xd) is served.
func (s *Server) rtimeRead(iOffset, size uint32) ([]byte, error) {
	if iOffset != ads.RTimeOffCpuSettings {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("rtime read offset 0x%X", iOffset))
	}
	s.rtime.mu.Lock()
	b := s.rtime.settings()
	s.rtime.mu.Unlock()
	return clampRead(b, size), nil
}

// rtimeReadWrite serves latency reads (offset 0x2) and
// latency resets (offset 0xb); the CPU id rides in the
// 4-byte write data. A reset zeroes the maximum only.
func (s *Server) rtimeReadWrite(req ads.ReadWriteRequest) ([]byte, error) {
	if len(req.WriteData) != 4 {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"rtime: CPU id size != 4")
	}
	cpuID := binary.LittleEndian.Uint32(req.WriteData)
	s.rtime.mu.Lock()
	defer s.rtime.mu.Unlock()
	if cpuID >= uint32(len(s.rtime.latency)) {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"rtime: CPU id out of range")
	}
	switch req.IOffset {
	case ads.RTimeOffLatencyRead:
		// Read-only; nothing to change.
	case ads.RTimeOffLatencyReset:
		s.rtime.latency[cpuID].maximum = 0
	default:
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("rtime offset 0x%X", req.IOffset))
	}
	l := s.rtime.latency[cpuID]
	b := make([]byte, 12)
	binary.LittleEndian.PutUint32(b[0:4], l.current)
	binary.LittleEndian.PutUint32(b[4:8], l.maximum)
	binary.LittleEndian.PutUint32(b[8:12], l.limit)
	return clampRead(b, req.ReadSize), nil
}
