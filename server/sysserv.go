package server

import "encoding/binary"

// sysServStateSize is the wire size of
// AdsSysServState struct, index group 240.
const sysServStateSize = 16

// sysServState builds the 16-byte AdsSysServState
// image for index group 240; hold s.mu.
func (s *Server) sysServState() []byte {
	b := make([]byte, sysServStateSize)
	binary.LittleEndian.PutUint16(b[0:2], s.state.AdsState)
	binary.LittleEndian.PutUint16(b[2:4], s.state.DevState)
	binary.LittleEndian.PutUint16(b[4:6], uint16(s.restartCounter))
	b[6] = defaultVersion.Version
	b[7] = defaultVersion.Revision
	binary.LittleEndian.PutUint16(b[8:10], defaultVersion.Build)
	// platform (10) and osType (11) stay 0: the vendored
	// client never reads them.
	binary.LittleEndian.PutUint16(b[12:14], uint16(s.restartCounter)<<8)
	// reserved (14..16) stays 0.
	return b
}
