package server

import "encoding/binary"

// defaultVersion is the version triple reported by READDEVICEINFO. The
// vendored reference has no server-side version of its own — the
// integration mock reports 1/1/1000 (mock_server.cpp:306-319), the only
// empirically verified device-info payload in this repo — so the server
// matches it until a real versioning scheme exists.
var defaultVersion = Version{Version: 1, Revision: 1, Build: 1000}

// nameFieldLen is the fixed device-name field width in the
// READDEVICEINFO payload (TwinCAT limit; AdsLib.cpp:127 NAME_LENGTH=16).
const nameFieldLen = 16

// Version mirrors the C++ AdsVersion (standalone/AdsDef.h:311-320):
// version u8, revision u8, build u16.
type Version struct {
	Version  uint8
	Revision uint8
	Build    uint16
}

// deviceInfoPayload builds the CmdReadDeviceInfo response: 24 bytes,
// {Result u32=0, Version u8, Revision u8, Build u16, Name[16] NUL-padded}
// — the layout AdsSyncReadDeviceInfoReqEx parses (standalone/AdsLib.cpp
// :118-140) and the integration mock emits. Names longer than 16 bytes
// are truncated (roadmap S4: truncate or error; truncation keeps the
// device usable and matches TwinCAT's fixed-width name field).
func (s *Server) deviceInfoPayload() []byte {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint32(b[0:4], 0) // Result
	b[4] = defaultVersion.Version
	b[5] = defaultVersion.Revision
	binary.LittleEndian.PutUint16(b[6:8], defaultVersion.Build)
	name := s.name
	if len(name) > nameFieldLen {
		name = name[:nameFieldLen]
	}
	copy(b[8:24], name) // NUL-padded by make
	return b
}
