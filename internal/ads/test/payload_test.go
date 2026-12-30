package ads_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

func TestReadRequestEncode(t *testing.T) {
	r := ads.ReadRequest{IGroup: 0xF003, IOffset: 0x1234, Size: 4}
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
	w := ads.WriteRequest{IGroup: 0xF002, IOffset: 0, Size: 3, Data: []byte{1, 2, 3}}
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
	r := ads.ReadWriteRequest{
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
	w := ads.WriteControlRequest{AdsState: 5, DevState: 4, Data: []byte{1, 2}}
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
	a := ads.AddDevNoteRequest{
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
	d := ads.DelDevNoteRequest{Handle: 0x12345678}
	got := d.Encode()
	want := []byte{0x78, 0x56, 0x34, 0x12}
	if !bytes.Equal(got, want) {
		t.Errorf("Encode() = %x, want %x", got, want)
	}
}

func TestEmptyRequestPayloads(t *testing.T) {
	if got := (ads.ReadStateRequest{}).Encode(); len(got) != 0 {
		t.Errorf("ads.ReadStateRequest payload = %x, want empty", got)
	}
	if got := (ads.ReadDeviceInfoRequest{}).Encode(); len(got) != 0 {
		t.Errorf("ads.ReadDeviceInfoRequest payload = %x, want empty", got)
	}
}

func TestParseReadResponse(t *testing.T) {
	payload := []byte{
		0x00, 0x00, 0x00, 0x00, // result 0
		0x04, 0x00, 0x00, 0x00, // read length 4
		0xDE, 0xAD, 0xBE, 0xEF, // data
	}
	r, err := ads.ParseReadResponse(payload)
	if err != nil {
		t.Fatalf("ParseReadResponse: %v", err)
	}
	if r.Result != 0 || !bytes.Equal(r.Data, []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Errorf("ads.ParseReadResponse = %+v", r)
	}

	// ads.Error codes still parse; ads.Check decides.
	payload[0] = 0x10
	r, err = ads.ParseReadResponse(payload)
	if err != nil {
		t.Fatalf("ParseReadResponse: %v", err)
	}
	if err := ads.Check(r.Result, "read"); err == nil {
		t.Errorf("non-zero result did not produce an error via ads.Check")
	}

	if _, err := ads.ParseReadResponse(payload[:7]); err == nil {
		t.Errorf("short payload: want error")
	}
}

func TestParseWriteResponse(t *testing.T) {
	r, err := ads.ParseWriteResponse([]byte{0x00, 0x00, 0x00, 0x00})
	if err != nil || r.Result != 0 {
		t.Errorf("ads.ParseWriteResponse = %+v, %v", r, err)
	}
	if _, err := ads.ParseWriteResponse([]byte{0x00}); err == nil {
		t.Errorf("short payload: want error")
	}
}

func TestParseReadWriteResponse(t *testing.T) {
	payload := []byte{
		0x00, 0x00, 0x00, 0x00, // result
		0x02, 0x00, 0x00, 0x00, // read length
		0x01, 0x02,
	}
	r, err := ads.ParseReadWriteResponse(payload)
	if err != nil {
		t.Fatalf("ParseReadWriteResponse: %v", err)
	}
	if r.ReadSize != 2 || !bytes.Equal(r.Data, []byte{1, 2}) {
		t.Errorf("ads.ParseReadWriteResponse = %+v", r)
	}
	if _, err := ads.ParseReadWriteResponse(payload[:7]); err == nil {
		t.Errorf("short payload: want error")
	}
}

func TestParseStateResponse(t *testing.T) {
	payload := []byte{
		0x00, 0x00, 0x00, 0x00, // result
		0x05, 0x00, // ads state RUN
		0x04, 0x00, // dev state
	}
	r, err := ads.ParseStateResponse(payload)
	if err != nil {
		t.Fatalf("ParseStateResponse: %v", err)
	}
	if r.AdsState != ads.StateRun || r.DevState != 4 {
		t.Errorf("ads.ParseStateResponse = %+v", r)
	}
	if _, err := ads.ParseStateResponse(payload[:7]); err == nil {
		t.Errorf("short payload: want error")
	}
}

func TestParseDeviceInfoResponse(t *testing.T) {
	name := make([]byte, 16)
	copy(name, "TwinCAT 3 PLC")
	payload := make([]byte, 0, 8+len(name))
	payload = append(payload,
		0x00, 0x00, 0x00, 0x00, // result
		0x03,       // version
		0x01,       // revision
		0x2C, 0x01, // build 300
	)
	payload = append(payload, name...)
	r, err := ads.ParseDeviceInfoResponse(payload)
	if err != nil {
		t.Fatalf("ParseDeviceInfoResponse: %v", err)
	}
	if r.Version != 3 || r.Revision != 1 || r.Build != 300 {
		t.Errorf("version fields = %+v", r)
	}
	if r.Name != "TwinCAT 3 PLC" {
		t.Errorf("Name = %q", r.Name)
	}
	if _, err := ads.ParseDeviceInfoResponse(payload[:23]); err == nil {
		t.Errorf("short payload: want error")
	}
}

// ads.ParseDeviceInfoResponse cuts name at first NUL.
func TestParseDeviceInfoResponseNameTerminatesAtNUL(t *testing.T) {
	name := []byte("AB\x00garbage\x00\x00\x00\x00\x00\x00") // 10 + 6 = 16 bytes
	payload := make([]byte, 0, 8+len(name))
	payload = append(payload,
		0x00, 0x00, 0x00, 0x00, // result
		0x01, 0x02, 0x03, 0x04, // version/revision/build
	)
	payload = append(payload, name...)
	r, err := ads.ParseDeviceInfoResponse(payload)
	if err != nil {
		t.Fatalf("ParseDeviceInfoResponse: %v", err)
	}
	if r.Name != "AB" {
		t.Errorf("Name = %q, want %q", r.Name, "AB")
	}
}

// ads.EncodeDevNotePush/ads.ParseDevNotePush round-trip.
func TestEncodeDecodeDevNotePushRoundTrip(t *testing.T) {
	stamps := []ads.DevNoteStamp{
		{
			Timestamp: 116444736000000000 + 12345,
			Samples: []ads.DevNoteSample{
				{Handle: 42, Data: []byte{0xAB, 0xCD}},
				{Handle: 7, Data: []byte{1, 2, 3, 4, 5, 6, 7, 8}},
			},
		},
		{
			Timestamp: 116444736000000000 + 67890,
			Samples: []ads.DevNoteSample{
				{Handle: 42, Data: nil}, // empty sample: size 0, no bytes
			},
		},
	}
	payload := ads.EncodeDevNotePush(stamps)
	if l := binary.LittleEndian.Uint32(payload[0:4]); int(l) != len(payload)-4 {
		t.Errorf("L = %d, want len(payload)-4 = %d", l, len(payload)-4)
	}
	got, err := ads.ParseDevNotePush(payload)
	if err != nil {
		t.Fatalf("ParseDevNotePush: %v", err)
	}
	if len(got.Stamps) != 2 {
		t.Fatalf("stamps = %d, want 2", len(got.Stamps))
	}
	if got.Stamps[0].Timestamp != stamps[0].Timestamp {
		t.Errorf("stamp 0 timestamp = %d, want %d", got.Stamps[0].Timestamp, stamps[0].Timestamp)
	}
	if len(got.Stamps[0].Samples) != 2 ||
		got.Stamps[0].Samples[0].Handle != 42 ||
		!bytes.Equal(got.Stamps[0].Samples[0].Data, []byte{0xAB, 0xCD}) ||
		got.Stamps[0].Samples[1].Handle != 7 ||
		!bytes.Equal(got.Stamps[0].Samples[1].Data, []byte{1, 2, 3, 4, 5, 6, 7, 8}) {
		t.Errorf("stamp 0 samples = %+v", got.Stamps[0].Samples)
	}
	if got.Stamps[1].Timestamp != stamps[1].Timestamp ||
		len(got.Stamps[1].Samples) != 1 ||
		got.Stamps[1].Samples[0].Handle != 42 ||
		len(got.Stamps[1].Samples[0].Data) != 0 {
		t.Errorf("stamp 1 = %+v", got.Stamps[1])
	}
}

// ads.ParseDevNotePush matches the C++ ring layout.
func TestParseDevNotePushGolden(t *testing.T) {
	// One stamp, one sample; L = 4 + 12 + 8 + 2 bytes.
	payload := []byte{
		26, 0, 0, 0, // L = len(payload) - 4
		1, 0, 0, 0, // numStamps
		0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // timestamp
		1, 0, 0, 0, // numSamples
		0xEF, 0xBE, 0xAD, 0xDE, // hNotify 0xdeadbeef
		0x02, 0, 0, 0, // sample size
		0xAB, 0xCD, // sample data
	}
	n, err := ads.ParseDevNotePush(payload)
	if err != nil {
		t.Fatalf("ParseDevNotePush: %v", err)
	}
	if len(n.Stamps) != 1 || len(n.Stamps[0].Samples) != 1 {
		t.Fatalf("ads.ParseDevNotePush = %+v", n)
	}
	st := n.Stamps[0]
	if st.Timestamp != 1 {
		t.Errorf("timestamp = %d, want 1", st.Timestamp)
	}
	s := st.Samples[0]
	if s.Handle != 0xdeadbeef || !bytes.Equal(s.Data, []byte{0xAB, 0xCD}) {
		t.Errorf("sample = %+v", s)
	}
}

// ads.ParseDevNotePush rejects malformed payloads.
func TestParseDevNotePushErrors(t *testing.T) {
	good := ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: 1,
		Samples:   []ads.DevNoteSample{{Handle: 42, Data: []byte{0xAB, 0xCD}}},
	}})

	bad := append([]byte{}, good...)
	bad[0] = 0xFF // L no longer matches len(payload)-4
	if _, err := ads.ParseDevNotePush(bad); err == nil {
		t.Errorf("L mismatch: want error")
	}
	if _, err := ads.ParseDevNotePush(good[:8]); err == nil {
		t.Errorf("truncated stamp header: want error")
	}
	// Truncated data, L kept valid: sample bound err.
	trunc := append([]byte{}, good[:len(good)-1]...)
	binary.LittleEndian.PutUint32(trunc[0:4], uint32(len(trunc)-4))
	if _, err := ads.ParseDevNotePush(trunc); err == nil {
		t.Errorf("truncated sample data: want error")
	}
	if _, err := ads.ParseDevNotePush(good[:7]); err == nil {
		t.Errorf("undersized payload: want error")
	}
	// Trailing bytes, L valid: must not be swallowed.
	trailing := append([]byte{}, good...)
	trailing = append(trailing, 0x00, 0x00, 0x00)
	binary.LittleEndian.PutUint32(trailing[0:4], uint32(len(trailing)-4))
	if _, err := ads.ParseDevNotePush(trailing); err == nil {
		t.Errorf("trailing bytes: want error")
	}
}

// Request builders survive ads.EncodeFrame/ads.DecodeFrame.
func TestRequestRoundTripThroughFrame(t *testing.T) {
	req := ads.WriteRequest{IGroup: 0xF002, IOffset: 8, Size: 2, Data: []byte{7, 8}}
	h := goldenHeaderStruct()
	h.CmdId = ads.CmdWrite
	h.Length = uint32(len(req.Encode()))

	frame := ads.EncodeFrame(h, req.Encode())
	gotHeader, payload, err := ads.DecodeFrame(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if gotHeader.CmdId != ads.CmdWrite {
		t.Errorf("cmdId = %#04X", gotHeader.CmdId)
	}
	if binary.LittleEndian.Uint32(payload[0:4]) != 0xF002 ||
		binary.LittleEndian.Uint32(payload[4:8]) != 8 ||
		binary.LittleEndian.Uint32(payload[8:12]) != 2 ||
		!bytes.Equal(payload[12:], []byte{7, 8}) {
		t.Errorf("payload mismatch: %x", payload)
	}
}

// Every request type round-trips through a frame.
func TestFrameRoundTripAllRequestTypes(t *testing.T) {
	tests := []struct {
		name    string
		cmdId   uint16
		payload []byte
	}{
		{"ads.ReadRequest", ads.CmdRead, ads.ReadRequest{IGroup: 0xF002, IOffset: 8, Size: 4}.Encode()},
		{"ads.WriteRequest", ads.CmdWrite, ads.WriteRequest{IGroup: 0xF002, IOffset: 8, Size: 2, Data: []byte{7, 8}}.Encode()},
		{"ads.ReadWriteRequest", ads.CmdReadWrite, ads.ReadWriteRequest{IGroup: 0xF002, IOffset: 0, ReadSize: 4, WriteSize: 2, WriteData: []byte{1, 2}}.Encode()},
		{"ads.ReadStateRequest", ads.CmdReadState, ads.ReadStateRequest{}.Encode()},
		{"ads.WriteControlRequest", ads.CmdWriteControl, ads.WriteControlRequest{AdsState: 0x0004, DevState: 0x0000, Data: []byte{9}}.Encode()},
		{"ads.ReadDeviceInfoRequest", ads.CmdReadDeviceInfo, ads.ReadDeviceInfoRequest{}.Encode()},
		{"ads.AddDevNoteRequest", ads.CmdAddDevNote, ads.AddDevNoteRequest{IGroup: 0xF100, IOffset: 0, CbSample: 1, TransMode: 1, MaxDelay: 100, CycleTime: 1000000}.Encode()},
		{"ads.DelDevNoteRequest", ads.CmdDelDevNote, ads.DelDevNoteRequest{Handle: 42}.Encode()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := goldenHeaderStruct()
			h.CmdId = tt.cmdId
			h.Length = uint32(len(tt.payload))

			frame := ads.EncodeFrame(h, tt.payload)
			gotHeader, gotPayload, err := ads.DecodeFrame(bytes.NewReader(frame))
			if err != nil {
				t.Fatalf("DecodeFrame: %v", err)
			}
			if gotHeader.CmdId != tt.cmdId {
				t.Errorf("cmdId = %#04X, want %#04X", gotHeader.CmdId, tt.cmdId)
			}
			if !bytes.Equal(gotPayload, tt.payload) {
				t.Errorf("payload = %x, want %x", gotPayload, tt.payload)
			}
		})
	}
}
