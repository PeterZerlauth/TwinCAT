package ads

import (
	"encoding/binary"
	"fmt"
)

// PortConnect is the router's private port-open handshake, shared by the
// client (which sends it) and the router (which answers it). Unlike the
// CmdOpenPort control frame it is NOT an AoE frame: it is a short raw exchange
// on the TCP connection, sent before any AMS/TCP frame, so a single definition
// here keeps client, router and the test mocks in agreement.
//
// Request (8 bytes, client → router), sent immediately after the TCP dial:
//
//	[0:2]  uint16 magic 0x1000 (little-endian)
//	[2:6]  uint32 body length = 2 (little-endian)
//	[6:8]  body (two zero bytes)
//
// Response (14 bytes, router → client):
//
//	[0:2]   uint16 magic 0x1000 (little-endian)
//	[2:6]   uint32 body length = 8 (little-endian)
//	[6:12]  the router's NetId (6 bytes)
//	[12:14] the allocated client port (uint16, little-endian)
//
// Because a normal AoE frame carries reserved = 0x0000 in its first two TCP
// header bytes, the 0x1000 magic unambiguously marks a PortConnect request:
// IsPortConnectRequest distinguishes it from a frame without consuming bytes.
const (
	// PortConnectMagic marks a PortConnect request/response. It equals the
	// value real TwinCAT's router sends, so the handshake works against both.
	PortConnectMagic uint16 = 0x1000

	// PortConnectRequestSize is the size of the request in bytes.
	PortConnectRequestSize = 8
	// PortConnectResponseSize is the size of the response in bytes.
	PortConnectResponseSize = 14
)

// EncodePortConnectRequest returns the 8-byte PortConnect request a client
// writes immediately after dialing the router.
func EncodePortConnectRequest() []byte {
	b := make([]byte, PortConnectRequestSize)
	binary.LittleEndian.PutUint16(b[0:2], PortConnectMagic)
	binary.LittleEndian.PutUint32(b[2:6], 2) // body length
	// b[6:8] stays zero.
	return b
}

// IsPortConnectRequest reports whether prefix begins a PortConnect request.
// prefix must hold at least the first 2 bytes (the magic); callers that peek a
// fixed window (e.g. 6 bytes) can pass it whole. Normal AoE frames carry
// reserved 0x0000, so only the 0x1000 magic matches.
func IsPortConnectRequest(prefix []byte) bool {
	return len(prefix) >= 2 &&
		binary.LittleEndian.Uint16(prefix[0:2]) == PortConnectMagic
}

// EncodePortConnectResponse builds the 14-byte PortConnect response the router
// sends back: its own NetId and the allocated client port.
func EncodePortConnectResponse(netId NetId, port uint16) []byte {
	b := make([]byte, PortConnectResponseSize)
	binary.LittleEndian.PutUint16(b[0:2], PortConnectMagic)
	binary.LittleEndian.PutUint32(b[2:6], 8) // body length
	copy(b[6:12], netId[:])
	binary.LittleEndian.PutUint16(b[12:14], port)
	return b
}

// ParsePortConnectResponse validates a 14-byte PortConnect response and
// returns the router's NetId and the allocated port.
func ParsePortConnectResponse(resp []byte) (NetId, uint16, error) {
	var n NetId
	if len(resp) < PortConnectResponseSize {
		return n, 0, fmt.Errorf("ads: port-connect response too short: %d < %d",
			len(resp), PortConnectResponseSize)
	}
	if got := binary.LittleEndian.Uint16(resp[0:2]); got != PortConnectMagic {
		return n, 0, fmt.Errorf("ads: port-connect response bad magic: 0x%04X", got)
	}
	if got := binary.LittleEndian.Uint32(resp[2:6]); got != 8 {
		return n, 0, fmt.Errorf("ads: port-connect response bad body length: %d", got)
	}
	copy(n[:], resp[6:12])
	port := binary.LittleEndian.Uint16(resp[12:14])
	return n, port, nil
}
