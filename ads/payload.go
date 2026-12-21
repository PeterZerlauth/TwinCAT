package ads

import (
	"encoding/binary"
	"fmt"
)

// Request payload structs. Each Encode() returns the bytes that follow the
// 32-byte AoE header on the wire.

// ReadRequest is the payload of a CmdRead request (12 bytes).
type ReadRequest struct {
	IGroup  uint32
	IOffset uint32
	Size    uint32
}

// Encode serializes the request payload.
func (r ReadRequest) Encode() []byte {
	b := make([]byte, 12)
	binary.LittleEndian.PutUint32(b[0:4], r.IGroup)
	binary.LittleEndian.PutUint32(b[4:8], r.IOffset)
	binary.LittleEndian.PutUint32(b[8:12], r.Size)
	return b
}

// WriteRequest is the payload of a CmdWrite request (12 bytes + data).
type WriteRequest struct {
	IGroup  uint32
	IOffset uint32
	Size    uint32
	Data    []byte
}

// Encode serializes the request payload.
func (w WriteRequest) Encode() []byte {
	b := make([]byte, 12, 12+len(w.Data))
	binary.LittleEndian.PutUint32(b[0:4], w.IGroup)
	binary.LittleEndian.PutUint32(b[4:8], w.IOffset)
	binary.LittleEndian.PutUint32(b[8:12], w.Size)
	return append(b, w.Data...)
}

// ReadWriteRequest is the payload of a CmdReadWrite request
// (16 bytes + write data).
type ReadWriteRequest struct {
	IGroup    uint32
	IOffset   uint32
	ReadSize  uint32
	WriteSize uint32
	WriteData []byte
}

// Encode serializes the request payload.
func (r ReadWriteRequest) Encode() []byte {
	b := make([]byte, 16, 16+len(r.WriteData))
	binary.LittleEndian.PutUint32(b[0:4], r.IGroup)
	binary.LittleEndian.PutUint32(b[4:8], r.IOffset)
	binary.LittleEndian.PutUint32(b[8:12], r.ReadSize)
	binary.LittleEndian.PutUint32(b[12:16], r.WriteSize)
	return append(b, r.WriteData...)
}

// ReadStateRequest is the payload of a CmdReadState request (empty).
type ReadStateRequest struct{}

// Encode serializes the request payload.
func (ReadStateRequest) Encode() []byte {
	return []byte{}
}

// WriteControlRequest is the payload of a CmdWriteControl request
// (8 bytes + data).
type WriteControlRequest struct {
	AdsState uint16
	DevState uint16
	Data     []byte
}

// Encode serializes the request payload.
func (w WriteControlRequest) Encode() []byte {
	b := make([]byte, 8, 8+len(w.Data))
	binary.LittleEndian.PutUint16(b[0:2], w.AdsState)
	binary.LittleEndian.PutUint16(b[2:4], w.DevState)
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(w.Data)))
	return append(b, w.Data...)
}

// ReadDeviceInfoRequest is the payload of a CmdReadDeviceInfo request
// (empty).
type ReadDeviceInfoRequest struct{}

// Encode serializes the request payload.
func (ReadDeviceInfoRequest) Encode() []byte {
	return []byte{}
}

// AddDevNoteRequest is the payload of a CmdAddDevNote request (40 bytes).
type AddDevNoteRequest struct {
	IGroup    uint32
	IOffset   uint32
	CbSample  uint32
	TransMode uint32
	MaxDelay  uint32
	CycleTime uint32
	Reserved  [16]byte
}

// Encode serializes the request payload.
func (a AddDevNoteRequest) Encode() []byte {
	b := make([]byte, 40)
	binary.LittleEndian.PutUint32(b[0:4], a.IGroup)
	binary.LittleEndian.PutUint32(b[4:8], a.IOffset)
	binary.LittleEndian.PutUint32(b[8:12], a.CbSample)
	binary.LittleEndian.PutUint32(b[12:16], a.TransMode)
	binary.LittleEndian.PutUint32(b[16:20], a.MaxDelay)
	binary.LittleEndian.PutUint32(b[20:24], a.CycleTime)
	copy(b[24:40], a.Reserved[:])
	return b
}

// DelDevNoteRequest is the payload of a CmdDelDevNote request (4 bytes).
type DelDevNoteRequest struct {
	Handle uint32
}

// Encode serializes the request payload.
func (d DelDevNoteRequest) Encode() []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b[0:4], d.Handle)
	return b
}

// Response payload parsers. Each Parse takes the payload bytes that follow
// the 32-byte AoE header.

// ReadResponse is the payload of a CmdRead response: result, read length
// and the read data.
type ReadResponse struct {
	Result uint32
	Data   []byte
}

// ParseReadResponse parses a CmdRead response payload.
func ParseReadResponse(payload []byte) (ReadResponse, error) {
	if len(payload) < 8 {
		return ReadResponse{}, fmt.Errorf("ads: read response too short: %d < 8", len(payload))
	}
	return ReadResponse{
		Result: binary.LittleEndian.Uint32(payload[0:4]),
		Data:   payload[8:],
	}, nil
}

// WriteResponse is the payload of a CmdWrite response.
type WriteResponse struct {
	Result uint32
}

// ParseWriteResponse parses a CmdWrite response payload.
func ParseWriteResponse(payload []byte) (WriteResponse, error) {
	if len(payload) < 4 {
		return WriteResponse{}, fmt.Errorf("ads: write response too short: %d < 4", len(payload))
	}
	return WriteResponse{Result: binary.LittleEndian.Uint32(payload[0:4])}, nil
}

// ReadWriteResponse is the payload of a CmdReadWrite response: result,
// read length and the read data.
type ReadWriteResponse struct {
	Result   uint32
	ReadSize uint32
	Data     []byte
}

// ParseReadWriteResponse parses a CmdReadWrite response payload.
func ParseReadWriteResponse(payload []byte) (ReadWriteResponse, error) {
	if len(payload) < 8 {
		return ReadWriteResponse{}, fmt.Errorf("ads: read/write response too short: %d < 8", len(payload))
	}
	return ReadWriteResponse{
		Result:   binary.LittleEndian.Uint32(payload[0:4]),
		ReadSize: binary.LittleEndian.Uint32(payload[4:8]),
		Data:     payload[8:],
	}, nil
}

// StateResponse is the payload of a CmdReadState response.
type StateResponse struct {
	Result   uint32
	AdsState uint16
	DevState uint16
}

// ParseStateResponse parses a CmdReadState response payload.
func ParseStateResponse(payload []byte) (StateResponse, error) {
	if len(payload) < 8 {
		return StateResponse{}, fmt.Errorf("ads: state response too short: %d < 8", len(payload))
	}
	return StateResponse{
		Result:   binary.LittleEndian.Uint32(payload[0:4]),
		AdsState: binary.LittleEndian.Uint16(payload[4:6]),
		DevState: binary.LittleEndian.Uint16(payload[6:8]),
	}, nil
}

// DeviceInfoResponse is the payload of a CmdReadDeviceInfo response:
// version, revision, build and a NUL-padded 16-byte device name.
type DeviceInfoResponse struct {
	Result   uint32
	Version  uint8
	Revision uint8
	Build    uint16
	Name     string
}

// ParseDeviceInfoResponse parses a CmdReadDeviceInfo response payload.
func ParseDeviceInfoResponse(payload []byte) (DeviceInfoResponse, error) {
	if len(payload) < 24 {
		return DeviceInfoResponse{}, fmt.Errorf("ads: device info response too short: %d < 24", len(payload))
	}
	name := string(payload[8:24])
	for i := 0; i < len(name); i++ {
		if name[i] == 0 {
			name = name[:i]
			break
		}
	}
	return DeviceInfoResponse{
		Result:   binary.LittleEndian.Uint32(payload[0:4]),
		Version:  payload[4],
		Revision: payload[5],
		Build:    binary.LittleEndian.Uint16(payload[6:8]),
		Name:     name,
	}, nil
}

// DevNotePush is a device notification push (CmdDevNote): the standalone
// AdsNotificationHeader (timestamp u64, handle u32, sample size u32)
// followed by the sample bytes.
type DevNotePush struct {
	TimeStamp  uint64
	Handle     uint32
	SampleSize uint32
	Sample     []byte
}

// ParseDevNotePush parses a CmdDevNote notification payload.
func ParseDevNotePush(payload []byte) (DevNotePush, error) {
	if len(payload) < 16 {
		return DevNotePush{}, fmt.Errorf("ads: device notification too short: %d < 16", len(payload))
	}
	n := DevNotePush{
		TimeStamp:  binary.LittleEndian.Uint64(payload[0:8]),
		Handle:     binary.LittleEndian.Uint32(payload[8:12]),
		SampleSize: binary.LittleEndian.Uint32(payload[12:16]),
		Sample:     payload[16:],
	}
	if uint32(len(n.Sample)) != n.SampleSize {
		return DevNotePush{}, fmt.Errorf("ads: notification sample size mismatch: header %d, frame %d",
			n.SampleSize, len(n.Sample))
	}
	return n, nil
}
