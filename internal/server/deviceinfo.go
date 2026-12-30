package server

import "encoding/binary"

// defaultVersion is the version triple reported
// by READDEVICEINFO.
var defaultVersion = Version{Version: 1, Revision: 1, Build: 1000}

// nameFieldLen is the device-name field width in the
// READDEVICEINFO payload (TwinCAT limit).
const nameFieldLen = 16

// Version mirrors the C++ AdsVersion: version u8,
// revision u8, build u16.
type Version struct {
	Version  uint8
	Revision uint8
	Build    uint16
}

// deviceInfoPayload builds the 24-byte device-info
// response; long names are truncated.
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
