package server

import (
	"encoding/binary"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// resultPayload builds a {Result u32} payload.
func (s *Server) resultPayload(code uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, code)
	return b
}

// readDataPayload builds a READ success payload:
// {Result=0, ReadLength, data}.
func (s *Server) readDataPayload(data []byte) []byte {
	b := make([]byte, 8+len(data))
	binary.LittleEndian.PutUint32(b[0:4], 0)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
	copy(b[8:], data)
	return b
}

// readErrorPayload builds a read failure payload.
// Errors must be 8 bytes; the client rejects short.
func (s *Server) readErrorPayload(err error) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b[0:4], ads.ErrorCode(err))
	return b
}
