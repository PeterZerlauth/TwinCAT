package server

import "encoding/binary"

// sysServStateSize is the wire size of TwinCAT's AdsSysServState — the
// packed, little-endian struct the SYSTEMSERVICE_SYSSERV_STATE index group
// (ads.IGrpSysServState, 240) returns. The vendored reference static_asserts
// it at 16 bytes (SysServAccess.cpp:67).
const sysServStateSize = 16

// sysServState builds the 16-byte AdsSysServState image for index group
// 240. The layout mirrors the vendored AdsSysServState (SysServAccess.cpp:
// 25-52), every multi-byte field little endian:
//
//	0  u16  adsState       current ADS state
//	2  u16  devState       current device state
//	4  u16  restartIndex   == restartCounter (restart generation)
//	6  u8   version        defaultVersion.Version
//	7  u8   revision       defaultVersion.Revision
//	8  u16  build          defaultVersion.Build
//	10 u8   platform       0 — the vendored client never reads it
//	11 u8   osType         0 — the vendored client never reads it
//	12 u16  flags          bits 8..11 carry restartCounter
//	14 u16  reserved       0
//
// The client (SysServAccess::Reconfig) reads exactly three things from this
// struct — adsState, devState and the restart counter in flags — so the
// remaining fields carry the server's identity but are not load-bearing.
//
// Callers must hold s.mu: it reads s.state and s.restartCounter.
func (s *Server) sysServState() []byte {
	b := make([]byte, sysServStateSize)
	binary.LittleEndian.PutUint16(b[0:2], s.state.AdsState)
	binary.LittleEndian.PutUint16(b[2:4], s.state.DevState)
	binary.LittleEndian.PutUint16(b[4:6], uint16(s.restartCounter))
	b[6] = defaultVersion.Version
	b[7] = defaultVersion.Revision
	binary.LittleEndian.PutUint16(b[8:10], defaultVersion.Build)
	// platform (10) and osType (11) stay 0: the vendored client never
	// reads them and the reference reports no platform identity of its own.
	binary.LittleEndian.PutUint16(b[12:14], uint16(s.restartCounter)<<8)
	// reserved (14..16) stays 0.
	return b
}
