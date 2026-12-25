package ads

import "testing"

// TestConstantsMatchCHeader protects the port and command id constants
// against typos by pinning them to the values in AdsDef.h / AmsHeader.h.
func TestConstantsMatchCHeader(t *testing.T) {
	consts := []struct {
		name string
		got  uint16
		want uint16
	}{
		{"PortLogger", PortLogger, 100},
		{"PortRTTime", PortRTTime, 200},
		{"PortTrace", PortTrace, 290},
		{"PortIO", PortIO, 300},
		{"PortSPS", PortSPS, 400},
		{"PortNC", PortNC, 500},
		{"PortISG", PortISG, 550},
		{"PortPCS", PortPCS, 600},
		{"PortPLC", PortPLC, 801},
		{"PortPLCRTS2", PortPLCRTS2, 811},
		{"PortPLCRTS3", PortPLCRTS3, 821},
		{"PortPLCRTS4", PortPLCRTS4, 831},
		{"PortPLCTC3", PortPLCTC3, 851},
		{"DefaultRouterPort", DefaultRouterPort, 0xBF02},

		{"CmdReadDeviceInfo", CmdReadDeviceInfo, 0x01},
		{"CmdRead", CmdRead, 0x02},
		{"CmdWrite", CmdWrite, 0x03},
		{"CmdReadState", CmdReadState, 0x04},
		{"CmdWriteControl", CmdWriteControl, 0x05},
		{"CmdAddDevNote", CmdAddDevNote, 0x06},
		{"CmdDelDevNote", CmdDelDevNote, 0x07},
		{"CmdDevNote", CmdDevNote, 0x08},
		{"CmdReadWrite", CmdReadWrite, 0x09},

		{"StateFlagRequest", StateFlagRequest, 0x0004},
		{"StateFlagResponse", StateFlagResponse, 0x0005},
	}
	for _, c := range consts {
		if c.got != c.want {
			t.Errorf("%s = %#04X, want %#04X", c.name, c.got, c.want)
		}
	}
}

// TestDataTypesMatchADSDATATYPEID pins the symbol data type codes to the
// official ADSDATATYPEID table (TwinCAT 2 ADS manual §4.7.1, TwinCAT 3
// Tc2_Utilities and TwinCAT.Ads AdsDatatypeId — all identical). BOOL is
// ADST_BIT = 0x21; there is no data type code 0x01. Regression guard for
// the DTBool fix of 2026-12-21.
func TestDataTypesMatchADSDATATYPEID(t *testing.T) {
	consts := []struct {
		name string
		got  uint32
		want uint32
	}{
		{"DTVoid", DTVoid, 0x00},
		{"DTInt", DTInt, 0x02},
		{"DTDInt", DTDInt, 0x03},
		{"DTReal", DTReal, 0x04},
		{"DTLReal", DTLReal, 0x05},
		{"DTSInt", DTSInt, 0x10},
		{"DTByte", DTByte, 0x11},
		{"DTWord", DTWord, 0x12},
		{"DTDWord", DTDWord, 0x13},
		{"DTLInt", DTLInt, 0x14},
		{"DTLWord", DTLWord, 0x15},
		{"DTString", DTString, 0x1E},
		{"DTWString", DTWString, 0x1F},
		{"DTBool", DTBool, 0x21},
		{"DTBigType", DTBigType, 0x41},
	}
	for _, c := range consts {
		if c.got != c.want {
			t.Errorf("%s = %#04X, want %#04X", c.name, c.got, c.want)
		}
	}
}

// TestPrivateCmdIdsDoNotCollide ensures the private control-plane cmdIds
// stay out of the standard ADS service space.
func TestPrivateCmdIdsDoNotCollide(t *testing.T) {
	standard := []uint16{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09}
	private := []uint16{CmdOpenPort, CmdClosePort, CmdRegisterPort}
	for _, p := range private {
		for _, s := range standard {
			if p == s {
				t.Errorf("private cmdId %#04X collides with standard %#04X", p, s)
			}
		}
	}
	if PortBase != 30000 || NumPortsMax != 128 {
		t.Errorf("port range = %d..%d, want 30000..30127",
			PortBase, PortBase+NumPortsMax-1)
	}
}
