package server

import (
	"encoding/binary"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// parseReadRequest parses an AoERequestHeader.
// tail holds the symbol name for name-based groups.
func parseReadRequest(payload []byte) (ads.ReadRequest, []byte, error) {
	if len(payload) < 12 {
		return ads.ReadRequest{}, nil,
			symError(ads.ErrDeviceInvalidParam.Code, "read: payload shorter than 12 bytes")
	}
	req := ads.ReadRequest{
		IGroup:  binary.LittleEndian.Uint32(payload[0:4]),
		IOffset: binary.LittleEndian.Uint32(payload[4:8]),
		Size:    binary.LittleEndian.Uint32(payload[8:12]),
	}
	return req, payload[12:], nil
}

// parseWriteRequest parses a write request header.
// Declared size must match the data length.
func parseWriteRequest(payload []byte) (ads.WriteRequest, error) {
	if len(payload) < 12 {
		return ads.WriteRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "write: payload shorter than 12 bytes")
	}
	req := ads.WriteRequest{
		IGroup:  binary.LittleEndian.Uint32(payload[0:4]),
		IOffset: binary.LittleEndian.Uint32(payload[4:8]),
		Size:    binary.LittleEndian.Uint32(payload[8:12]),
		Data:    payload[12:],
	}
	if req.Size != uint32(len(req.Data)) {
		return ads.WriteRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "write: declared size does not match data length")
	}
	return req, nil
}

// parseReadWriteRequest parses a read/write header.
// Declared write size must match the data length.
func parseReadWriteRequest(payload []byte) (ads.ReadWriteRequest, error) {
	if len(payload) < 16 {
		return ads.ReadWriteRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "read/write: payload shorter than 16 bytes")
	}
	req := ads.ReadWriteRequest{
		IGroup:    binary.LittleEndian.Uint32(payload[0:4]),
		IOffset:   binary.LittleEndian.Uint32(payload[4:8]),
		ReadSize:  binary.LittleEndian.Uint32(payload[8:12]),
		WriteSize: binary.LittleEndian.Uint32(payload[12:16]),
		WriteData: payload[16:],
	}
	if req.WriteSize != uint32(len(req.WriteData)) {
		return ads.ReadWriteRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "read/write: declared write size does not match data length")
	}
	return req, nil
}

// parseWriteControlRequest parses a write-control
// request header and its optional data.
func parseWriteControlRequest(payload []byte) (ads.WriteControlRequest, error) {
	if len(payload) < 8 {
		return ads.WriteControlRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "write control: payload shorter than 8 bytes")
	}
	req := ads.WriteControlRequest{
		AdsState: binary.LittleEndian.Uint16(payload[0:2]),
		DevState: binary.LittleEndian.Uint16(payload[2:4]),
		Data:     payload[8:],
	}
	dataLen := binary.LittleEndian.Uint32(payload[4:8])
	if dataLen != uint32(len(req.Data)) {
		return ads.WriteControlRequest{},
			symError(ads.ErrDeviceInvalidParam.Code, "write control: declared data length does not match")
	}
	return req, nil
}
