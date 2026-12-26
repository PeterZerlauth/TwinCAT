package ads

import (
	"encoding/binary"
	"errors"
)

// Wire header sizes.
const (
	// TcpHeaderSize is the AMS/TCP framing header size.
	// 6 bytes: u16 reserved + u32 LE length.
	TcpHeaderSize = 6
	// HeaderSize is the size of the AoE header (32 bytes).
	HeaderSize = 32
)

// ErrShortHeader: buffer too small for a header.
var ErrShortHeader = errors.New("ads: buffer too short for header")

// Header is the 32-byte AoE header (little-endian).
// Field order and sizes are pinned by tests.
type Header struct {
	TargetNetId NetId
	TargetPort  uint16
	SourceNetId NetId
	SourcePort  uint16
	CmdId       uint16
	StateFlags  uint16
	Length      uint32
	ErrorCode   uint32
	InvokeId    uint32
}

// Encode serializes the header into exactly 32 bytes.
func (h Header) Encode() []byte {
	b := make([]byte, HeaderSize)
	copy(b[0:6], h.TargetNetId[:])
	binary.LittleEndian.PutUint16(b[6:8], h.TargetPort)
	copy(b[8:14], h.SourceNetId[:])
	binary.LittleEndian.PutUint16(b[14:16], h.SourcePort)
	binary.LittleEndian.PutUint16(b[16:18], h.CmdId)
	binary.LittleEndian.PutUint16(b[18:20], h.StateFlags)
	binary.LittleEndian.PutUint32(b[20:24], h.Length)
	binary.LittleEndian.PutUint32(b[24:28], h.ErrorCode)
	binary.LittleEndian.PutUint32(b[28:32], h.InvokeId)
	return b
}

// DecodeHeader parses a 32-byte AoE header.
// The buffer must be at least HeaderSize bytes.
func DecodeHeader(b []byte) (Header, error) {
	var h Header
	if len(b) < HeaderSize {
		return h, ErrShortHeader
	}
	copy(h.TargetNetId[:], b[0:6])
	h.TargetPort = binary.LittleEndian.Uint16(b[6:8])
	copy(h.SourceNetId[:], b[8:14])
	h.SourcePort = binary.LittleEndian.Uint16(b[14:16])
	h.CmdId = binary.LittleEndian.Uint16(b[16:18])
	h.StateFlags = binary.LittleEndian.Uint16(b[18:20])
	h.Length = binary.LittleEndian.Uint32(b[20:24])
	h.ErrorCode = binary.LittleEndian.Uint32(b[24:28])
	h.InvokeId = binary.LittleEndian.Uint32(b[28:32])
	return h, nil
}

// TcpHeader is the 6-byte AMS/TCP framing header:
// u16 reserved (ignored) + u32 little-endian length.
type TcpHeader struct {
	Reserved uint16
	Length   uint32
}

// EncodeTcpHeader builds the 6-byte framing header.
func EncodeTcpHeader(payloadLen int) []byte {
	b := make([]byte, TcpHeaderSize)
	binary.LittleEndian.PutUint32(b[2:6], uint32(HeaderSize+payloadLen))
	return b
}

// DecodeTcpHeader parses a 6-byte framing header.
func DecodeTcpHeader(b []byte) (TcpHeader, error) {
	var t TcpHeader
	if len(b) < TcpHeaderSize {
		return t, ErrShortHeader
	}
	t.Reserved = binary.LittleEndian.Uint16(b[0:2])
	t.Length = binary.LittleEndian.Uint32(b[2:6])
	return t, nil
}
