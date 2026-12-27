package ads_test

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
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
		{"ads.DTVoid", ads.DTVoid, 0x00},
		{"ads.DTInt", ads.DTInt, 0x02},
		{"ads.DTDInt", ads.DTDInt, 0x03},
		{"ads.DTReal", ads.DTReal, 0x04},
		{"ads.DTLReal", ads.DTLReal, 0x05},
		{"ads.DTSInt", ads.DTSInt, 0x10},
		{"ads.DTByte", ads.DTByte, 0x11},
		{"ads.DTWord", ads.DTWord, 0x12},
		{"ads.DTDWord", ads.DTDWord, 0x13},
		{"ads.DTLInt", ads.DTLInt, 0x14},
		{"ads.DTLWord", ads.DTLWord, 0x15},
		{"ads.DTString", ads.DTString, 0x1E},
		{"ads.DTWString", ads.DTWString, 0x1F},
		{"ads.DTBool", ads.DTBool, 0x21},
		{"ads.DTBigType", ads.DTBigType, 0x41},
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
