package ads_test

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// TestConstantsMatchCHeader pins ports and commands.
func TestConstantsMatchCHeader(t *testing.T) {
	consts := []struct {
		name string
		got  uint16
		want uint16
	}{
		{"ads.PortLogger", ads.PortLogger, 100},
		{"ads.PortRTTime", ads.PortRTTime, 200},
		{"ads.PortTrace", ads.PortTrace, 290},
		{"ads.PortIO", ads.PortIO, 300},
		{"ads.PortSPS", ads.PortSPS, 400},
		{"ads.PortNC", ads.PortNC, 500},
		{"ads.PortISG", ads.PortISG, 550},
		{"ads.PortPCS", ads.PortPCS, 600},
		{"ads.PortPLC", ads.PortPLC, 801},
		{"ads.PortPLCRTS2", ads.PortPLCRTS2, 811},
		{"ads.PortPLCRTS3", ads.PortPLCRTS3, 821},
		{"ads.PortPLCRTS4", ads.PortPLCRTS4, 831},
		{"ads.PortPLCTC3", ads.PortPLCTC3, 851},
		{"ads.DefaultRouterPort", ads.DefaultRouterPort, 0xBF02},

		{"ads.CmdReadDeviceInfo", ads.CmdReadDeviceInfo, 0x01},
		{"ads.CmdRead", ads.CmdRead, 0x02},
		{"ads.CmdWrite", ads.CmdWrite, 0x03},
		{"ads.CmdReadState", ads.CmdReadState, 0x04},
		{"ads.CmdWriteControl", ads.CmdWriteControl, 0x05},
		{"ads.CmdAddDevNote", ads.CmdAddDevNote, 0x06},
		{"ads.CmdDelDevNote", ads.CmdDelDevNote, 0x07},
		{"ads.CmdDevNote", ads.CmdDevNote, 0x08},
		{"ads.CmdReadWrite", ads.CmdReadWrite, 0x09},

		{"ads.StateFlagRequest", ads.StateFlagRequest, 0x0004},
		{"ads.StateFlagResponse", ads.StateFlagResponse, 0x0005},
	}
	for _, c := range consts {
		if c.got != c.want {
			t.Errorf("%s = %#04X, want %#04X", c.name, c.got, c.want)
		}
	}
}

// TestDataTypesMatchADSDATATYPEID pins ADS type codes.
func TestDataTypesMatchADSDATATYPEID(t *testing.T) {
	consts := []struct {
		name string
		got  uint32
		want uint32
	}{
		{"symbol.VOID", symbol.VOID, 0x00},
		{"symbol.INT", symbol.INT, 0x02},
		{"symbol.DINT", symbol.DINT, 0x03},
		{"symbol.REAL", symbol.REAL, 0x04},
		{"symbol.LREAL", symbol.LREAL, 0x05},
		{"symbol.SINT", symbol.SINT, 0x10},
		{"symbol.BYTE", symbol.BYTE, 0x11},
		{"symbol.WORD", symbol.WORD, 0x12},
		{"symbol.DWORD", symbol.DWORD, 0x13},
		{"symbol.LINT", symbol.LINT, 0x14},
		{"symbol.LWORD", symbol.LWORD, 0x15},
		{"symbol.STRING", symbol.STRING, 0x1E},
		{"symbol.WSTRING", symbol.WSTRING, 0x1F},
		{"symbol.BOOL", symbol.BOOL, 0x21},
		{"symbol.BIGTYPE", symbol.BIGTYPE, 0x41},
	}
	for _, c := range consts {
		if c.got != c.want {
			t.Errorf("%s = %#04X, want %#04X", c.name, c.got, c.want)
		}
	}
}

// TestPrivateCmdIdsDoNotCollide avoids standard ids.
func TestPrivateCmdIdsDoNotCollide(t *testing.T) {
	standard := []uint16{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09}
	private := []uint16{ads.CmdOpenPort, ads.CmdClosePort, ads.CmdRegisterPort}
	for _, p := range private {
		for _, s := range standard {
			if p == s {
				t.Errorf("private cmdId %#04X collides with standard %#04X", p, s)
			}
		}
	}
	if ads.PortBase != 30000 || ads.NumPortsMax != 128 {
		t.Errorf("port range = %d..%d, want 30000..30127",
			ads.PortBase, ads.PortBase+ads.NumPortsMax-1)
	}
}
