package server

import (
	"encoding/binary"
	"errors"

	"github.com/PeterZerlauth/TwinCAT/ads"
	zalloc "github.com/PeterZerlauth/TwinCAT/server/internal_zalloc"
)

// resultPayload builds a {Result u32} payload.
// The buffer lives in a; do not outlive the request.
func resultPayload(a *zalloc.Arena, code uint32) []byte {
	b, _ := a.Alloc(4)
	binary.LittleEndian.PutUint32(b, code)
	return b
}

// readDataPayload builds a READ success payload.
// {Result=0, ReadLength, data}; buffer lives in a.
func readDataPayload(a *zalloc.Arena, data []byte) []byte {
	b, _ := a.Alloc(8 + len(data))
	binary.LittleEndian.PutUint32(b[0:4], 0)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(data)))
	copy(b[8:], data)
	return b
}

// readErrorPayload builds a read failure payload.
// Errors must be 8 bytes; the client rejects short.
func readErrorPayload(a *zalloc.Arena, err error) []byte {
	b, _ := a.Alloc(8)
	binary.LittleEndian.PutUint32(b[0:4], errorCode(err))
	// Zero explicitly: arena memory is reused and the
	// client rejects a nonzero ReadLength.
	binary.LittleEndian.PutUint32(b[4:8], 0)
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
