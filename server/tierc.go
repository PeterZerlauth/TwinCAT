package server

// This file serves the Tier C index groups: synthetic
// TwinCAT services — dc-diag (0x2F), EtherCAT (0x5000 and
// 0x6..0x9), the PCI scan (router hardware 0x5) and the
// reserved groups. The wire protocol matches a real
// TwinCAT device; the device data is synthetic (no
// hardware behind it): reads return zero-filled bytes of
// the requested size, writes succeed without effect. See
// ads/roadmap.md.

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// dcDiagWrite serves one dc-diag command write: the
// clear/activate/deactivate offsets succeed and ignore the
// (zero-size) data; any other offset is an invalid param.
func (s *Server) dcDiagWrite(iOffset uint32) error {
	switch iOffset {
	case ads.DcStatOffClear, ads.DcStatOffActivate, ads.DcStatOffDeactivate:
		return nil
	default:
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("dc-diag offset 0x%X", iOffset))
	}
}

// pciScanRead serves the synthetic PCI bus scan: a zero
// SearchPciBusResNew result, so the client reports zero
// devices found. Only the SEARCHPCIBUS offset is served;
// the write data (the PCI ID) is ignored.
func (s *Server) pciScanRead(req ads.ReadWriteRequest) ([]byte, error) {
	if req.IOffset != ads.RouterOffSearchPciBus {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("router hardware offset 0x%X", req.IOffset))
	}
	return make([]byte, req.ReadSize), nil
}
