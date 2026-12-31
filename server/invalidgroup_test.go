package server

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// unimplementedGroups are index groups the Go server does
// not emulate. It answers them with a clean ErrInvalidGroup
// (0x702) rather than fabricated data — see ads/roadmap.md.
// The license groups 0x01010004/6/C/D are answered by a
// zero/empty stub in Tier B (license.go); their neighbors
// here stay rejected.
var unimplementedGroups = []uint32{
	0x01010005, // license-service group, not served
	0x0101000E, // license-service group, not served
}

// licenseGroups reject writes: LicenseAccess only ever
// reads them, so no write shape is defined.
var licenseGroups = []uint32{
	0x01010004, // license platform / counter info
	0x01010006, // license count / online info
	0x0101000C, // license name
	0x0101000D, // license id
}

// TestUnimplementedGroupsReject locks in that unsupported
// index groups return 0x702 (ErrInvalidGroup) on all three
// data commands.
func TestUnimplementedGroupsReject(t *testing.T) {
	s := testServer(t)
	for _, g := range unimplementedGroups {
		_, resp := call(t, s, ads.CmdRead, readPayload(g, 0, 64))
		if code := u32At(resp, 0); code != ads.ErrInvalidGroup.Code {
			t.Errorf("READ  group 0x%08X: code = 0x%04X, want 0x%04X",
				g, code, ads.ErrInvalidGroup.Code)
		}

		_, resp = call(t, s, ads.CmdWrite, readPayload(g, 0, 4, 0, 0, 0, 0))
		if code := u32At(resp, 0); code != ads.ErrInvalidGroup.Code {
			t.Errorf("WRITE group 0x%08X: code = 0x%04X, want 0x%04X",
				g, code, ads.ErrInvalidGroup.Code)
		}

		_, resp = call(t, s, ads.CmdReadWrite, rwPayload(g, 0, 0))
		if code := u32At(resp, 0); code != ads.ErrInvalidGroup.Code {
			t.Errorf("RW    group 0x%08X: code = 0x%04X, want 0x%04X",
				g, code, ads.ErrInvalidGroup.Code)
		}
	}
}

// TestLicenseGroupsRejectWrites locks in that the license
// groups accept reads (license_test.go) but no write.
func TestLicenseGroupsRejectWrites(t *testing.T) {
	s := testServer(t)
	for _, g := range licenseGroups {
		_, resp := call(t, s, ads.CmdWrite, readPayload(g, 0, 4, 0, 0, 0, 0))
		if code := u32At(resp, 0); code != ads.ErrInvalidGroup.Code {
			t.Errorf("WRITE group 0x%08X: code = 0x%04X, want 0x%04X",
				g, code, ads.ErrInvalidGroup.Code)
		}
	}
}
