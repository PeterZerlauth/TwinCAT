package server

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// systemServiceGroups are hardware/runtime-specific index
// groups (TwinCAT license service) the Go server does not
// emulate. It answers them with a clean ErrInvalidGroup
// (0x702) rather than fabricated data — see ads/roadmap.md.
var systemServiceGroups = []uint32{
	0x01010004, // license platform / counter info
	0x01010006, // license count / online info
	0x0101000C, // license name
	0x0101000D, // license id
}

// TestSystemServicesRejectWithInvalidGroup locks in the
// decision that unsupported system-service index groups
// return 0x702 (ErrInvalidGroup), never fake hardware data.
func TestSystemServicesRejectWithInvalidGroup(t *testing.T) {
	s := testServer(t)
	for _, g := range systemServiceGroups {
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
