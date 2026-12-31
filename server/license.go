package server

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// licenseRead serves the license platform-info and
// license-list index groups as a stub. No license data is
// emulated: the platform ID, system ID and volume number
// read back as zero and the license list is empty. This
// keeps the groups answering cleanly so the adstool
// license commands connect (see ads/roadmap.md).
func (s *Server) licenseRead(iGroup, iOffset, size uint32) ([]byte, error) {
	if iGroup == ads.IGrpLicenseList {
		// Only the license count is served, and it is 0.
		if iOffset == 0 && size == 4 {
			return make([]byte, 4), nil
		}
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"license list shape")
	}
	switch iOffset {
	case 0x2: // platform ID as one u16 (stub: 0)
		return clampRead(make([]byte, 2), size), nil
	case 0x1: // system ID as a 16-byte GUID (stub: zero)
		return clampRead(make([]byte, 16), size), nil
	case 0x5: // volume number as one u32 (stub: 0)
		return clampRead(make([]byte, 4), size), nil
	default:
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("license platform offset 0x%X", iOffset))
	}
}

// licenseNameRead serves the license name and order-
// number reads as a stub. With no licenses seeded, every
// license ID reads back empty, so the client prints N/A.
func (s *Server) licenseNameRead(iGroup uint32, req ads.ReadWriteRequest) ([]byte, error) {
	if iGroup != ads.IGrpLicenseName && iGroup != ads.IGrpLicenseOrderNo {
		return nil, symError(ads.ErrInvalidGroup.Code,
			"license name index group")
	}
	if len(req.WriteData) != 16 {
		return nil, symError(ads.ErrDeviceInvalidParam.Code,
			"license ID size != 16")
	}
	return nil, nil // no license matches; the client prints N/A
}
