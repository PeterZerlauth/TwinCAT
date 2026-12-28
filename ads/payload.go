package ads

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// Request payload structs (Encode returns wire bytes).

// ReadRequest is a CmdRead request payload (12 bytes).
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

// WriteRequest is a CmdWrite payload (12B + data).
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

// EncodeHeader serializes just the 12-byte request
// header, leaving Data out (for split-payload sends).
func (w WriteRequest) EncodeHeader() []byte {
	b := make([]byte, 12)
	binary.LittleEndian.PutUint32(b[0:4], w.IGroup)
	binary.LittleEndian.PutUint32(b[4:8], w.IOffset)
	binary.LittleEndian.PutUint32(b[8:12], w.Size)
	return b
}

// ReadWriteRequest is a CmdReadWrite payload.
// 16 bytes + write data.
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

// EncodeHeader serializes just the 16-byte request
// header, leaving WriteData out (for split-payload sends).
func (r ReadWriteRequest) EncodeHeader() []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint32(b[0:4], r.IGroup)
	binary.LittleEndian.PutUint32(b[4:8], r.IOffset)
	binary.LittleEndian.PutUint32(b[8:12], r.ReadSize)
	binary.LittleEndian.PutUint32(b[12:16], r.WriteSize)
	return b
}

// ReadStateRequest is a CmdReadState payload (empty).
type ReadStateRequest struct{}

// Encode serializes the request payload.
func (ReadStateRequest) Encode() []byte {
	return []byte{}
}

// WriteControlRequest is a CmdWriteControl payload.
// 8 bytes + data.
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

// ReadDeviceInfoRequest is an empty request payload.
type ReadDeviceInfoRequest struct{}

// Encode serializes the request payload.
func (ReadDeviceInfoRequest) Encode() []byte {
	return []byte{}
}

// AddDevNoteRequest: CmdAddDevNote payload (40B).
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

// DelDevNoteRequest: CmdDelDevNote payload (4B).
type DelDevNoteRequest struct {
	Handle uint32
}

// Encode serializes the request payload.
func (d DelDevNoteRequest) Encode() []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b[0:4], d.Handle)
	return b
}

// Response payload parsers.
// Parse takes the AoE payload bytes.

// ReadResponse is a CmdRead response: result and data.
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

// ReadWriteResponse is a CmdReadWrite response.
type ReadWriteResponse struct {
	Result   uint32
	ReadSize uint32
	Data     []byte
}

func ParseReadWriteResponse(payload []byte) (ReadWriteResponse, error) {
	if len(payload) < 8 {
		return ReadWriteResponse{}, fmt.Errorf(
			"ads: read/write response too short: %d < 8",
			len(payload),
		)
	}

	result := binary.LittleEndian.Uint32(payload[0:4])
	readSize := binary.LittleEndian.Uint32(payload[4:8])

	if uint32(len(payload)-8) != readSize {
		return ReadWriteResponse{}, fmt.Errorf(
			"ads: invalid read/write response size: declared=%d actual=%d",
			readSize,
			len(payload)-8,
		)
	}

	return ReadWriteResponse{
		Result:   result,
		ReadSize: readSize,
		Data:     payload[8:],
	}, nil
}

// StateResponse is a CmdReadState response payload.
type StateResponse struct {
	Result   uint32
	AdsState uint16
	DevState uint16
}

// ParseStateResponse parses a CmdReadState response.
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

// DeviceInfoResponse is a device-info response.
// Carries version, revision, build and device name.
type DeviceInfoResponse struct {
	Result   uint32
	Version  uint8
	Revision uint8
	Build    uint16
	Name     string
}

// ParseDeviceInfoResponse parses the response payload.
func ParseDeviceInfoResponse(payload []byte) (DeviceInfoResponse, error) {
	if len(payload) < 24 {
		return DeviceInfoResponse{}, fmt.Errorf("ads: device info response too short: %d < 24", len(payload))
	}
	return DeviceInfoResponse{
		Result:   binary.LittleEndian.Uint32(payload[0:4]),
		Version:  payload[4],
		Revision: payload[5],
		Build:    binary.LittleEndian.Uint16(payload[6:8]),
		Name:     string(nulTrimmed(payload[8:24])),
	}, nil
}

// DevNoteSample is one symbol sample of a device
// notification push.
type DevNoteSample struct {
	Handle uint32
	Data   []byte
}

// DevNoteStamp is one timestamped group of a push.
type DevNoteStamp struct {
	Timestamp uint64 // FILETIME: 100ns ticks since 1601-01-01
	Samples   []DevNoteSample
}

// DevNotePush is a decoded CmdDevNote push payload.
type DevNotePush struct {
	Stamps []DevNoteStamp
}

// EncodeDevNotePush serializes a push payload.
// Caller must set the AoE header Length itself.
func EncodeDevNotePush(stamps []DevNoteStamp) []byte {
	body := 4 // numStamps field
	for _, st := range stamps {
		body += 12 // timestamp u64 + numSamples u32
		for _, s := range st.Samples {
			body += 8 + len(s.Data) // hNotify u32 + size u32 + data
		}
	}
	b := make([]byte, 4+body)
	binary.LittleEndian.PutUint32(b[0:4], uint32(body)) // L = bytes after L
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(stamps)))
	off := 8
	for _, st := range stamps {
		binary.LittleEndian.PutUint64(b[off:off+8], st.Timestamp)
		off += 8
		binary.LittleEndian.PutUint32(b[off:off+4], uint32(len(st.Samples)))
		off += 4
		for _, s := range st.Samples {
			binary.LittleEndian.PutUint32(b[off:off+4], s.Handle)
			off += 4
			binary.LittleEndian.PutUint32(b[off:off+4], uint32(len(s.Data)))
			off += 4
			copy(b[off:], s.Data)
			off += len(s.Data)
		}
	}
	return b
}

// ParseDevNotePush parses a CmdDevNote push payload.
// Strict: length mismatches and truncation are errors.
func ParseDevNotePush(payload []byte) (DevNotePush, error) {
	if len(payload) < 8 {
		return DevNotePush{}, fmt.Errorf("ads: notification push too short: %d < 8", len(payload))
	}
	l := binary.LittleEndian.Uint32(payload[0:4])
	if int(l) != len(payload)-4 {
		return DevNotePush{}, fmt.Errorf("ads: notification length mismatch: L=%d, payload=%d bytes",
			l, len(payload))
	}
	numStamps := binary.LittleEndian.Uint32(payload[4:8])
	off, end := 8, len(payload)
	var push DevNotePush
	for i := uint32(0); i < numStamps; i++ {
		if off+12 > end {
			return DevNotePush{}, fmt.Errorf("ads: notification truncated in stamp %d", i)
		}
		st := DevNoteStamp{Timestamp: binary.LittleEndian.Uint64(payload[off : off+8])}
		off += 8
		numSamples := binary.LittleEndian.Uint32(payload[off : off+4])
		off += 4
		for j := uint32(0); j < numSamples; j++ {
			if off+8 > end {
				return DevNotePush{}, errors.New("ads: notification truncated in sample header")
			}
			s := DevNoteSample{Handle: binary.LittleEndian.Uint32(payload[off : off+4])}
			off += 4
			size := binary.LittleEndian.Uint32(payload[off : off+4])
			off += 4
			if uint32(end-off) < size {
				return DevNotePush{}, errors.New("ads: notification truncated in sample data")
			}
			s.Data = append(make([]byte, 0, size), payload[off:off+int(size)]...)
			off += int(size)
			st.Samples = append(st.Samples, s)
		}
		push.Stamps = append(push.Stamps, st)
	}
	if off != end {
		return DevNotePush{}, fmt.Errorf(
			"ads: notification has %d trailing byte(s) after %d stamp(s)", end-off, numStamps)
	}
	return push, nil
}

// FiletimeEpoch: 100ns ticks from 1601-01-01 to 1970.
const FiletimeEpoch = 116444736000000000

// FiletimeToTime converts a FILETIME to a time.Time.
func FiletimeToTime(ft uint64) time.Time {
	return time.Unix(0, int64(ft-FiletimeEpoch)*100)
}

// Sample is one decoded device notification sample.
// Handle is the notification handle (hNotify).
type Sample struct {
	Timestamp time.Time // push timestamp (wire format: FILETIME)
	Handle    uint32    // notification handle (hNotify)
	Value     []byte    // raw symbol value
}
