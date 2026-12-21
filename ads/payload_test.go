package ads

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestReadRequestEncode(t *testing.T) {
	r := ReadRequest{IGroup: 0xF003, IOffset: 0x1234, Size: 4}
	got := r.Encode()
	want := []byte{
		0x03, 0xf0, 0x00, 0x00, // iGroup 0xF003
		0x34, 0x12, 0x00, 0x00, // iOffset 0x1234
		0x04, 0x00, 0x00, 0x00, // size 4
	}
	if !bytes.Equal(got, want) {
		t.Errorf("Encode() = %x, want %x", got, want)
	}
}

func TestWriteRequestEncode(t *testing.T) {
	w := WriteRequest{IGroup: 0xF002, IOffset: 0, Size: 3, Data: []byte{1, 2, 3}}
	got := w.Encode()
	want := []byte{
		0x02, 0xf0, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00,
		0x03, 0x00, 0x00, 0x00,
		0x01, 0x02, 0x03,
	}
	if !bytes.Equal(got, want) {
		t.Errorf("Encode() = %x, want %x", got, want)
	}
}

func TestReadWriteRequestEncode(t *testing.T) {
	r := ReadWriteRequest{
		IGroup: 0xF005, IOffset: 0x10, ReadSize: 8, WriteSize: 2,
		WriteData: []byte{0xAA, 0xBB},
	}
	got := r.Encode()
	want := []byte{
		0x05, 0xf0, 0x00, 0x00,
		0x10, 0x00, 0x00, 0x00,
		0x08, 0x00, 0x00, 0x00, // read size
		0x02, 0x00, 0x00, 0x00, // write size
		0xAA, 0xBB,
	}
	if !bytes.Equal(got, want) {
		t.Errorf("Encode() = %x, want %x", got, want)
	}
}

func TestWriteControlRequestEncode(t *testing.T) {
	w := WriteControlRequest{AdsState: 5, DevState: 4, Data: []byte{1, 2}}
	got := w.Encode()
	want := []byte{
		0x05, 0x00, // ads state 5
		0x04, 0x00, // dev state 4
		0x02, 0x00, 0x00, 0x00, // data length
		0x01, 0x02,
	}
	if !bytes.Equal(got, want) {
		t.Errorf("Encode() = %x, want %x", got, want)
	}
}

func TestAddDevNoteRequestEncode(t *testing.T) {
	a := AddDevNoteRequest{
		IGroup: 0xF002, IOffset: 0x20, CbSample: 4, TransMode: 3,
		MaxDelay: 100, CycleTime: 10,
	}
	got := a.Encode()
	if len(got) != 40 {
		t.Fatalf("Encode() length = %d, want 40", len(got))
	}
	u32 := func(i int) uint32 { return binary.LittleEndian.Uint32(got[i : i+4]) }
	if u32(0) != 0xF002 || u32(4) != 0x20 || u32(8) != 4 ||
		u32(12) != 3 || u32(16) != 100 || u32(20) != 10 {
		t.Errorf("Encode() fields wrong: %x", got)
	}
}

func TestDelDevNoteRequestEncode(t *testing.T) {
	d := DelDevNoteRequest{Handle: 0x12345678}
	got := d.Encode()
	want := []byte{0x78, 0x56, 0x34, 0x12}
	if !bytes.Equal(got, want) {
		t.Errorf("Encode() = %x, want %x", got, want)
	}
}

func TestEmptyRequestPayloads(t *testing.T) {
	if got := (ReadStateRequest{}).Encode(); len(got) != 0 {
		t.Errorf("ReadStateRequest payload = %x, want empty", got)
	}
	if got := (ReadDeviceInfoRequest{}).Encode(); len(got) != 0 {
		t.Errorf("ReadDeviceInfoRequest payload = %x, want empty", got)
	}
}

func TestParseReadResponse(t *testing.T) {
	payload := []byte{
		0x00, 0x00, 0x00, 0x00, // result 0
		0x04, 0x00, 0x00, 0x00, // read length 4
		0xDE, 0xAD, 0xBE, 0xEF, // data
	}
	r, err := ParseReadResponse(payload)
	if err != nil {
		t.Fatalf("ParseReadResponse: %v", err)
	}
	if r.Result != 0 || !bytes.Equal(r.Data, []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Errorf("ParseReadResponse = %+v", r)
	}

	// Error code in result still parses; caller decides via Check.
	payload[0] = 0x10
	r, err = ParseReadResponse(payload)
	if err != nil {
		t.Fatalf("ParseReadResponse: %v", err)
	}
	if err := Check(r.Result, "read"); err == nil {
		t.Errorf("non-zero result did not produce an error via Check")
	}

	if _, err := ParseReadResponse(payload[:7]); err == nil {
		t.Errorf("short payload: want error")
	}
}

func TestParseWriteResponse(t *testing.T) {
	r, err := ParseWriteResponse([]byte{0x00, 0x00, 0x00, 0x00})
	if err != nil || r.Result != 0 {
		t.Errorf("ParseWriteResponse = %+v, %v", r, err)
	}
	if _, err := ParseWriteResponse([]byte{0x00}); err == nil {
		t.Errorf("short payload: want error")
	}
}

func TestParseReadWriteResponse(t *testing.T) {
	payload := []byte{
		0x00, 0x00, 0x00, 0x00, // result
		0x02, 0x00, 0x00, 0x00, // read length
		0x01, 0x02,
	}
	r, err := ParseReadWriteResponse(payload)
	if err != nil {
		t.Fatalf("ParseReadWriteResponse: %v", err)
	}
	if r.ReadSize != 2 || !bytes.Equal(r.Data, []byte{1, 2}) {
		t.Errorf("ParseReadWriteResponse = %+v", r)
	}
	if _, err := ParseReadWriteResponse(payload[:7]); err == nil {
		t.Errorf("short payload: want error")
	}
}

func TestParseStateResponse(t *testing.T) {
	payload := []byte{
		0x00, 0x00, 0x00, 0x00, // result
		0x05, 0x00, // ads state RUN
		0x04, 0x00, // dev state
	}
	r, err := ParseStateResponse(payload)
	if err != nil {
		t.Fatalf("ParseStateResponse: %v", err)
	}
	if r.AdsState != StateRun || r.DevState != 4 {
		t.Errorf("ParseStateResponse = %+v", r)
	}
	if _, err := ParseStateResponse(payload[:7]); err == nil {
		t.Errorf("short payload: want error")
	}
}

func TestParseDeviceInfoResponse(t *testing.T) {
	name := make([]byte, 16)
	copy(name, "TwinCAT 3 PLC")
	payload := []byte{
		0x00, 0x00, 0x00, 0x00, // result
		0x03,       // version
		0x01,       // revision
		0x2C, 0x01, // build 300
	}
	payload = append(payload, name...)
	r, err := ParseDeviceInfoResponse(payload)
	if err != nil {
		t.Fatalf("ParseDeviceInfoResponse: %v", err)
	}
	if r.Version != 3 || r.Revision != 1 || r.Build != 300 {
		t.Errorf("version fields = %+v", r)
	}
	if r.Name != "TwinCAT 3 PLC" {
		t.Errorf("Name = %q", r.Name)
	}
	if _, err := ParseDeviceInfoResponse(payload[:23]); err == nil {
		t.Errorf("short payload: want error")
	}
}

func TestParseDevNotePush(t *testing.T) {
	payload := []byte{
		0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // timestamp
		0x2A, 0x00, 0x00, 0x00, // handle 42
		0x02, 0x00, 0x00, 0x00, // sample size 2
		0xAB, 0xCD,
	}
	n, err := ParseDevNotePush(payload)
	if err != nil {
		t.Fatalf("ParseDevNotePush: %v", err)
	}
	if n.Handle != 42 || n.SampleSize != 2 || !bytes.Equal(n.Sample, []byte{0xAB, 0xCD}) {
		t.Errorf("ParseDevNotePush = %+v", n)
	}

	// Sample size mismatch → error.
	bad := append([]byte{}, payload...)
	bad[12] = 0x05
	if _, err := ParseDevNotePush(bad); err == nil {
		t.Errorf("sample size mismatch: want error")
	}
	if _, err := ParseDevNotePush(payload[:15]); err == nil {
		t.Errorf("short payload: want error")
	}
}

// TestRequestRoundTripThroughFrame verifies a request built with the
// payload builders survives a full frame encode/decode cycle.
func TestRequestRoundTripThroughFrame(t *testing.T) {
	req := WriteRequest{IGroup: 0xF002, IOffset: 8, Size: 2, Data: []byte{7, 8}}
	h := goldenHeaderStruct()
	h.CmdId = CmdWrite
	h.Length = uint32(len(req.Encode()))

	frame := EncodeFrame(h, req.Encode())
	gotHeader, payload, err := DecodeFrame(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if gotHeader.CmdId != CmdWrite {
		t.Errorf("cmdId = %#04X", gotHeader.CmdId)
	}
	// Re-derive the request fields from the payload.
	if binary.LittleEndian.Uint32(payload[0:4]) != 0xF002 ||
		binary.LittleEndian.Uint32(payload[4:8]) != 8 ||
		binary.LittleEndian.Uint32(payload[8:12]) != 2 ||
		!bytes.Equal(payload[12:], []byte{7, 8}) {
		t.Errorf("payload mismatch: %x", payload)
	}
}
