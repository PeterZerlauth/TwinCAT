package ads

import (
	"encoding/binary"
	"fmt"
)

// PortConnect: the router's private port-open handshake.
// Raw TCP, not an AoE frame; layout pinned by tests.
const (
	// PortConnectMagic marks PortConnect frames.
	// It matches what real TwinCAT routers send.
	PortConnectMagic uint16 = 0x1000

	// PortConnectRequestSize is the request size.
	PortConnectRequestSize = 8
	// PortConnectResponseSize is the response size.
	PortConnectResponseSize = 14
)

// EncodePortConnectRequest returns the 8-byte request.
func EncodePortConnectRequest() []byte {
	b := make([]byte, PortConnectRequestSize)
	binary.LittleEndian.PutUint16(b[0:2], PortConnectMagic)
	binary.LittleEndian.PutUint32(b[2:6], 2) // body length
	// b[6:8] stays zero.
	return b
}

// IsPortConnectRequest reports whether prefix starts
// with the PortConnect magic.
func IsPortConnectRequest(prefix []byte) bool {
	return len(prefix) >= 2 &&
		binary.LittleEndian.Uint16(prefix[0:2]) == PortConnectMagic
}

// EncodePortConnectResponse builds the 14-byte response:
// router NetId plus allocated client port.
func EncodePortConnectResponse(netId NetId, port uint16) []byte {
	b := make([]byte, PortConnectResponseSize)
	binary.LittleEndian.PutUint16(b[0:2], PortConnectMagic)
	binary.LittleEndian.PutUint32(b[2:6], 8) // body length
	copy(b[6:12], netId[:])
	binary.LittleEndian.PutUint16(b[12:14], port)
	return b
}

// ParsePortConnectResponse validates and decodes
// a PortConnect response.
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
