package ads

// Address is a complete AMS address: NetId plus AMS port.
type Address struct {
	NetId NetId
	Port  uint16
}

// AMS port numbers (AdsDef.h: enum AMSPORT).
const (
	PortLogger  uint16 = 100
	PortRTTime  uint16 = 200
	PortTrace   uint16 = 290 // R0_RTIME + 90
	PortIO      uint16 = 300
	PortSPS     uint16 = 400
	PortNC      uint16 = 500
	PortISG     uint16 = 550
	PortPCS     uint16 = 600
	PortPLC     uint16 = 801
	PortPLCRTS2 uint16 = 811
	PortPLCRTS3 uint16 = 821
	PortPLCRTS4 uint16 = 831
	PortPLCTC3  uint16 = 851
)

// Transport port constants.
const (
	PortBase          = 30000 // first local AMS port
	NumPortsMax       = 128   // ports 30000..30127
	DefaultRouterPort = 48898 // 0xBF02, AMS/TCP router
	SecurePort        = 8016  // TLS router (phase 2)
)
