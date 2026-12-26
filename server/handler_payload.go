package server

import (
	"encoding/binary"
	"errors"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// resultPayload builds a {Result u32} payload.
// The buffer comes from the Server's allocator.
func (s *Server) resultPayload(code uint32) []byte {
	b := s.alloc.Alloc(4)
	binary.LittleEndian.PutUint32(b, code)
	return b
}

// readDataPayload builds a READ success payload.
// {Result=0, ReadLength, data} from the allocator.
func (s *Server) readDataPayload(data []byte) []byte {
	b := s.alloc.Alloc(8 + len(data))
	binary.LittleEndian.PutUint32(b[0:4], 0)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
	copy(b[8:], data)
	return b
}

// readErrorPayload builds a read failure payload.
// Errors must be 8 bytes; the client rejects short.
func (s *Server) readErrorPayload(err error) []byte {
	b := s.alloc.Alloc(8)
	binary.LittleEndian.PutUint32(b[0:4], errorCode(err))
	return b
}

// errorCode lifts the ADS code out of an error.
// Non-ads.Error values report as device errors.
func errorCode(err error) uint32 {
	var ae *ads.Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ads.ErrDeviceError.Code
}
