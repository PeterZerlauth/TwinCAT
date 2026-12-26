package ads

import (
	"encoding/binary"
	"fmt"
	"time"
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
	return DeviceInfoResponse{
		Result:   binary.LittleEndian.Uint32(payload[0:4]),
		Version:  payload[4],
		Revision: payload[5],
		Build:    binary.LittleEndian.Uint16(payload[6:8]),
		Name:     string(nulTrimmed(payload[8:24])),
	}, nil
}

// Device notification push (CmdDevNote, 0x08) wire format. The payload is
// a length-prefixed stream of stamps, each stamp carrying one FILETIME
// timestamp and the samples of that event:
//
//	[u32 L][u32 numStamps]
//	  per stamp: [u64 timestamp][u32 numSamples]
//	    per sample: [u32 hNotify][u32 size][size data bytes]
//
// L counts the bytes after the L field itself (numStamps + stamps +
// samples), so L == len(payload)-4. The client prepends the AoE header
// length P to this stream in its ring buffer and the dispatcher requires
// the first payload u32 to equal P-4 (standalone/NotificationDispatcher.cpp
// :56-194, standalone/AmsConnection.cpp:354-392); a sample's size must not
// exceed the cbLength the client declared in its ADD request. One stamp per
// event with any number of samples is valid.
//
// DevNoteSample is one symbol sample of a push: the notification handle
// (hNotify) it belongs to and the sample bytes.
type DevNoteSample struct {
	Handle uint32
	Data   []byte
}

// DevNoteStamp is one timestamped group of a push. TwinCAT batches every
// sample produced for one event under a single timestamp.
type DevNoteStamp struct {
	Timestamp uint64 // FILETIME: 100ns ticks since 1601-01-01
	Samples   []DevNoteSample
}

// DevNotePush is a decoded CmdDevNote push payload: the stamp stream.
type DevNotePush struct {
	Stamps []DevNoteStamp
}

// EncodeDevNotePush serializes a push payload (the server side of the
// format above). The returned payload's AoE header Length must be set to
// len(result) by the caller — EncodeFrame does not rewrite it.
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

// ParseDevNotePush parses a CmdDevNote push payload (the bytes after the
// 32-byte AoE header). It is strict: a length mismatch or a truncated
// stamp/sample is an error, mirroring the bounds the C++ dispatcher enforces
// before it skips a malformed notification.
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
				return DevNotePush{}, fmt.Errorf("ads: notification truncated in sample header")
			}
			s := DevNoteSample{Handle: binary.LittleEndian.Uint32(payload[off : off+4])}
			off += 4
			size := binary.LittleEndian.Uint32(payload[off : off+4])
			off += 4
			if uint32(end-off) < size {
				return DevNotePush{}, fmt.Errorf("ads: notification truncated in sample data")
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

// FiletimeEpoch is the FILETIME offset: 100ns ticks between 1601-01-01 and
// 1970-01-01. Push timestamps are FILETIMEs (AdsNotificationHeader
// .nTimeStamp, AdsDef.h:412).
const FiletimeEpoch = 116444736000000000

// FiletimeToTime converts a FILETIME (100ns ticks since 1601-01-01) to a
// time.Time.
func FiletimeToTime(ft uint64) time.Time {
	return time.Unix(0, int64(ft-FiletimeEpoch)*100)
}

// Sample is one decoded device notification sample: a single symbol value
// at the push's timestamp, as delivered on a client's Notifications channel
// (roadmap phase 2). Handle is the notification handle (hNotify) the sample
// belongs to: the client routes samples by it, and callers pass it to
// DelNotification to cancel the notification.
type Sample struct {
	Timestamp time.Time // push timestamp (wire format: FILETIME)
	Handle    uint32    // notification handle (hNotify)
	Value     []byte    // raw symbol value
}
