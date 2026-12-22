package server

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sync"
	"testing"

	"github.com/PeterZerlauth/Beckhoff/ads"
)

// testServer builds a server with a fixed symbol layout (AMS port 851,
// the port the router-facing tests register and address):
// handle 1 MAIN.nCounter (DINT, writable, 42),
// handle 2 MAIN.byFlag   (BOOL, writable, true),
// handle 3 MAIN.roConst  (WORD, read-only, 0x0102).
func testServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer("TESTSERVER", 851)
	tbl := s.Table()
	if _, err := tbl.Add("MAIN.nCounter", ads.DTDInt, []byte{42, 0, 0, 0}, true); err != nil {
		t.Fatalf("Add nCounter: %v", err)
	}
	if _, err := tbl.Add("MAIN.byFlag", ads.DTBool, []byte{1}, true); err != nil {
		t.Fatalf("Add byFlag: %v", err)
	}
	if _, err := tbl.Add("MAIN.roConst", ads.DTWord, []byte{0x02, 0x01}, false); err != nil {
		t.Fatalf("Add roConst: %v", err)
	}
	return s
}

// readPayload builds a CmdRead/CmdWrite request payload: the 12-byte
// AoERequestHeader plus an optional tail (the symbol name for the
// name-based index groups).
func readPayload(igrp, iofs, size uint32, tail ...byte) []byte {
	p := make([]byte, 12, 12+len(tail))
	binary.LittleEndian.PutUint32(p[0:4], igrp)
	binary.LittleEndian.PutUint32(p[4:8], iofs)
	binary.LittleEndian.PutUint32(p[8:12], size)
	return append(p, tail...)
}

// rwPayload builds a CmdReadWrite request payload: the 16-byte
// AoEReadWriteReqHeader plus the write data.
func rwPayload(igrp, iofs, readSize uint32, writeData ...byte) []byte {
	p := make([]byte, 16, 16+len(writeData))
	binary.LittleEndian.PutUint32(p[0:4], igrp)
	binary.LittleEndian.PutUint32(p[4:8], iofs)
	binary.LittleEndian.PutUint32(p[8:12], readSize)
	binary.LittleEndian.PutUint32(p[12:16], uint32(len(writeData)))
	return append(p, writeData...)
}

func u32Bytes(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

func u32At(b []byte, off int) uint32 { return binary.LittleEndian.Uint32(b[off : off+4]) }

func u16At(b []byte, off int) uint16 { return binary.LittleEndian.Uint16(b[off : off+2]) }

// reqHeader builds a request header with distinguishable addresses.
func reqHeader(cmdId uint16) ads.Header {
	return ads.Header{
		TargetNetId: ads.NetId{1, 2, 3, 4},
		TargetPort:  851,
		SourceNetId: ads.NetId{0x0A, 0x0B},
		SourcePort:  30001,
		CmdId:       cmdId,
		StateFlags:  ads.StateFlagRequest,
		InvokeId:    0x1234,
	}
}

// call dispatches one request and fails the test on a Go error (v1 never
// produces one).
func call(t *testing.T, s *Server, cmdId uint16, payload []byte) (ads.Header, []byte) {
	t.Helper()
	hdr, resp, err := s.HandleFrame(ads.Addr{}, reqHeader(cmdId), payload)
	if err != nil {
		t.Fatalf("HandleFrame: %v", err)
	}
	return hdr, resp
}

func TestHandleFrameHeaderContract(t *testing.T) {
	s := testServer(t)
	hdr, payload := call(t, s, ads.CmdReadState, nil)

	// Target and source are swapped (AdsLibUnitTest/main.cpp:1456).
	if hdr.TargetNetId != (ads.NetId{0x0A, 0x0B}) || hdr.TargetPort != 30001 {
		t.Errorf("response target = %v:%d, want 10.11:30001", hdr.TargetNetId, hdr.TargetPort)
	}
	if hdr.SourceNetId != (ads.NetId{1, 2, 3, 4}) || hdr.SourcePort != 851 {
		t.Errorf("response source = %v:%d, want 1.2.3.4:851", hdr.SourceNetId, hdr.SourcePort)
	}
	if hdr.CmdId != ads.CmdReadState {
		t.Errorf("CmdId = 0x%04X, want 0x%04X", hdr.CmdId, ads.CmdReadState)
	}
	if hdr.InvokeId != 0x1234 {
		t.Errorf("InvokeId = 0x%X, want 0x1234", hdr.InvokeId)
	}
	if hdr.StateFlags != ads.StateFlagResponse {
		t.Errorf("StateFlags = 0x%04X, want StateFlagResponse", hdr.StateFlags)
	}
	if hdr.ErrorCode != 0 {
		t.Errorf("ErrorCode = 0x%X, want 0 (errors travel in the payload Result)", hdr.ErrorCode)
	}
	if hdr.Length != uint32(len(payload)) {
		t.Errorf("Length = %d, want %d (payload length)", hdr.Length, len(payload))
	}
}

func TestHandleFrameReadDeviceInfo(t *testing.T) {
	s := testServer(t)
	_, payload := call(t, s, ads.CmdReadDeviceInfo, nil)
	if len(payload) != 24 {
		t.Fatalf("payload = %d bytes, want 24", len(payload))
	}
	info, err := ads.ParseDeviceInfoResponse(payload)
	if err != nil {
		t.Fatalf("ParseDeviceInfoResponse: %v", err)
	}
	if info.Result != 0 {
		t.Errorf("Result = 0x%X, want 0", info.Result)
	}
	if info.Name != "TESTSERVER" {
		t.Errorf("Name = %q, want TESTSERVER", info.Name)
	}
	// Placeholder version triple, matching the integration mock
	// (mock_server.cpp:311-313).
	if info.Version != 1 || info.Revision != 1 || info.Build != 1000 {
		t.Errorf("version = %d/%d/%d, want 1/1/1000", info.Version, info.Revision, info.Build)
	}
}

func TestHandleFrameReadState(t *testing.T) {
	s := testServer(t)
	if err := s.SetState(ads.StateRun, 0); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	_, payload := call(t, s, ads.CmdReadState, nil)
	if len(payload) != 8 {
		t.Fatalf("payload = %d bytes, want exactly 8", len(payload))
	}
	if got := u32At(payload, 0); got != 0 {
		t.Errorf("Result = 0x%X, want 0", got)
	}
	if got := u16At(payload, 4); got != ads.StateRun {
		t.Errorf("AdsState = %d, want %d", got, ads.StateRun)
	}
	if got := u16At(payload, 6); got != 0 {
		t.Errorf("DevState = %d, want 0", got)
	}
}

func TestHandleFrameWriteControl(t *testing.T) {
	s := testServer(t)

	// Valid state pair: stored, answered {Result=0}.
	wr := ads.WriteControlRequest{AdsState: ads.StateRun, DevState: 0}.Encode()
	_, payload := call(t, s, ads.CmdWriteControl, wr)
	if len(payload) != 4 || u32At(payload, 0) != 0 {
		t.Fatalf("payload = %x, want 4 zero bytes", payload)
	}
	if st := s.State(); st.AdsState != ads.StateRun {
		t.Errorf("state after WRITECONTROL = %+v, want adsState %d", st, ads.StateRun)
	}

	// State >= 20 would break the C++ client's GetState (out_of_range),
	// so it is rejected (roadmap S1 decision).
	wr = ads.WriteControlRequest{AdsState: 20, DevState: 0}.Encode()
	_, payload = call(t, s, ads.CmdWriteControl, wr)
	if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("result = 0x%X, want ErrDeviceInvalidParam 0x%X", got, ads.ErrDeviceInvalidParam.Code)
	}

	// Declared data length mismatch: bad payload.
	wr = append(ads.WriteControlRequest{AdsState: 5, DevState: 0, Data: []byte{1, 2}}.Encode(), 0)
	_, payload = call(t, s, ads.CmdWriteControl, wr)
	if got := u32At(payload, 0); got != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("result = 0x%X, want ErrDeviceInvalidParam", got)
	}
}

func TestHandleFrameUnknownCmd(t *testing.T) {
	s := testServer(t)
	// ADD (0x06) and DEL (0x07) are served (notification.go): an empty
	// payload fails their length checks with ErrDeviceInvalidParam in a
	// 4-byte {Result} payload. An inbound push (0x08 — the server never
	// receives one; pushes are server-initiated) and anything else unknown
	// answer ErrServiceNotSupported, also 4 bytes.
	for _, tc := range []struct {
		cmdId uint16
		want  uint32
	}{
		{ads.CmdAddDevNote, ads.ErrDeviceInvalidParam.Code},
		{ads.CmdDelDevNote, ads.ErrDeviceInvalidParam.Code},
		{ads.CmdDevNote, ads.ErrServiceNotSupported.Code},
		{0x7F, ads.ErrServiceNotSupported.Code},
	} {
		_, payload := call(t, s, tc.cmdId, nil)
		if len(payload) != 4 {
			t.Fatalf("cmd 0x%04X: payload = %d bytes, want 4", tc.cmdId, len(payload))
		}
		if got := u32At(payload, 0); got != tc.want {
			t.Errorf("cmd 0x%04X: result = 0x%X, want 0x%X", tc.cmdId, got, tc.want)
		}
	}
}

func TestHandleFrameRead(t *testing.T) {
	s := testServer(t)
	name := []byte("MAIN.nCounter")

	tests := []struct {
		name       string
		payload    []byte
		wantResult uint32
		wantData   []byte // nil: only the result is checked
	}{
		{
			name:       "handle by name",
			payload:    readPayload(ads.IGrpSymHndByName, 0, 4, name...),
			wantResult: 0,
			wantData:   u32Bytes(1), // first symbol added
		},
		{
			name:       "handle by name, trailing NUL tolerated",
			payload:    readPayload(ads.IGrpSymHndByName, 0, 4, append(name, 0)...),
			wantResult: 0,
			wantData:   u32Bytes(1),
		},
		{
			name:       "value by name",
			payload:    readPayload(ads.IGrpSymValByName, 0, 4, name...),
			wantResult: 0,
			wantData:   []byte{42, 0, 0, 0},
		},
		{
			name:       "value by name clamped to requested size",
			payload:    readPayload(ads.IGrpSymValByName, 0, 2, name...),
			wantResult: 0,
			wantData:   []byte{42, 0},
		},
		{
			name:       "value by handle",
			payload:    readPayload(ads.IGrpSymValByHnd, 2, 1),
			wantResult: 0,
			wantData:   []byte{1}, // MAIN.byFlag
		},
		{
			name:       "value by unknown handle",
			payload:    readPayload(ads.IGrpSymValByHnd, 99, 4),
			wantResult: ads.ErrSymbolNotFound.Code,
		},
		{
			name:       "info by name",
			payload:    readPayload(ads.IGrpSymInfoByNameEx, 0, 64, name...),
			wantResult: 0,
			// Data checked below via ParseSymbolEntries.
		},
		{
			name:       "upload info",
			payload:    readPayload(ads.IGrpSymUploadInfo, 0, 8),
			wantResult: 0,
			// Data checked below: {count=3, blobSize}.
		},
		{
			name:       "device data adsState",
			payload:    readPayload(ads.IGrpDeviceData, ads.DevDataAdsState, 2),
			wantResult: 0,
			wantData:   []byte{byte(ads.StateConfig), 0}, // server starts in CONFIG
		},
		{
			name:       "device data devState",
			payload:    readPayload(ads.IGrpDeviceData, ads.DevDataDevState, 2),
			wantResult: 0,
			wantData:   []byte{0, 0},
		},
		{
			name:       "device data bad offset",
			payload:    readPayload(ads.IGrpDeviceData, 4, 2),
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
		{
			name:       "unknown index group",
			payload:    readPayload(0xF999, 0, 4),
			wantResult: ads.ErrInvalidGroup.Code,
		},
		{
			name:       "unknown symbol",
			payload:    readPayload(ads.IGrpSymValByName, 0, 4, []byte("MAIN.missing")...),
			wantResult: ads.ErrSymbolNotFound.Code,
		},
		{
			name:       "empty symbol name",
			payload:    readPayload(ads.IGrpSymValByName, 0, 4),
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
		{
			name:       "short payload",
			payload:    []byte{1, 2, 3, 4},
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, payload := call(t, s, ads.CmdRead, tt.payload)
			// READ errors use the 8-byte {Result, ReadLength=0} shape:
			// the client parses READ responses as AoEReadResponseHeader.
			if tt.wantResult != 0 {
				if len(payload) != 8 {
					t.Fatalf("error payload = %d bytes, want 8", len(payload))
				}
				if got := u32At(payload, 0); got != tt.wantResult {
					t.Fatalf("result = 0x%X, want 0x%X", got, tt.wantResult)
				}
				if got := u32At(payload, 4); got != 0 {
					t.Errorf("ReadLength = %d, want 0 on error", got)
				}
				return
			}
			if len(payload) < 8 {
				t.Fatalf("payload = %d bytes, want >= 8", len(payload))
			}
			if got := u32At(payload, 0); got != 0 {
				t.Fatalf("result = 0x%X, want 0", got)
			}
			readLen := u32At(payload, 4)
			if int(readLen) != len(payload)-8 {
				t.Fatalf("ReadLength = %d, want %d", readLen, len(payload)-8)
			}
			data := payload[8:]
			if tt.wantData != nil && !bytes.Equal(data, tt.wantData) {
				t.Errorf("data = %x, want %x", data, tt.wantData)
			}
			// Cross-checks for the blob-shaped groups.
			switch u32At(tt.payload, 0) {
			case ads.IGrpSymInfoByNameEx:
				entries, err := ads.ParseSymbolEntries(data)
				if err != nil {
					t.Fatalf("ParseSymbolEntries: %v", err)
				}
				if len(entries) != 1 || entries[0].Name != "MAIN.nCounter" ||
					entries[0].DataType != ads.DTDInt || entries[0].Size != 4 {
					t.Errorf("entries = %+v", entries)
				}
			case ads.IGrpSymUploadInfo:
				count, size := u32At(data, 0), u32At(data, 4)
				if count != 3 || size == 0 {
					t.Errorf("upload info = {%d, %d}, want {3, >0}", count, size)
				}
				// The advertised blob size must match the upload read.
				_, up := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymUpload, 0, size))
				entries, err := ads.ParseSymbolEntries(up[8:])
				if err != nil {
					t.Fatalf("upload blob: %v", err)
				}
				if len(entries) != 3 || uint32(len(up)-8) != size {
					t.Errorf("upload blob = %d entries/%d bytes, want 3/%d", len(entries), len(up)-8, size)
				}
			}
		})
	}
}

func TestHandleFrameWrite(t *testing.T) {
	s := testServer(t)

	tests := []struct {
		name       string
		payload    []byte
		wantResult uint32
		checkTable bool // verify the symbol value changed
		wantValue  []byte
	}{
		{
			name:       "value by handle",
			payload:    readPayload(ads.IGrpSymValByHnd, 1, 4, 7, 0, 0, 0),
			wantResult: 0,
			checkTable: true,
			wantValue:  []byte{7, 0, 0, 0},
		},
		{
			name:       "value by unknown handle",
			payload:    readPayload(ads.IGrpSymValByHnd, 99, 4, 1, 0, 0, 0),
			wantResult: ads.ErrSymbolNotFound.Code,
		},
		{
			name:       "write to read-only symbol",
			payload:    readPayload(ads.IGrpSymValByHnd, 3, 2, 1, 0),
			wantResult: ads.ErrAccessDenied.Code,
		},
		{
			name:       "value size mismatch",
			payload:    readPayload(ads.IGrpSymValByHnd, 1, 2, 1, 2),
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
		{
			name:       "declared size does not match data",
			payload:    readPayload(ads.IGrpSymValByHnd, 1, 9, 1, 0, 0, 0),
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
		{
			name:       "release handle in data (AdsLib flow)",
			payload:    readPayload(ads.IGrpSymReleaseHnd, 0, 4, u32Bytes(2)...),
			wantResult: 0,
		},
		{
			name:       "release handle in offset",
			payload:    readPayload(ads.IGrpSymReleaseHnd, 1, 0),
			wantResult: 0,
		},
		{
			name:       "release unknown handle",
			payload:    readPayload(ads.IGrpSymReleaseHnd, 0, 4, u32Bytes(99)...),
			wantResult: ads.ErrSymbolNotFound.Code,
		},
		{
			name: "name-based write rejected",
			payload: func() []byte {
				n := []byte("MAIN.nCounter")
				return readPayload(ads.IGrpSymValByName, 0, uint32(len(n)), n...)
			}(),
			wantResult: ads.ErrInvalidGroup.Code,
		},
		{
			name:       "unknown index group",
			payload:    readPayload(ads.IGrpSymDownload, 0, 1, 0),
			wantResult: ads.ErrInvalidGroup.Code,
		},
		{
			name:       "short payload",
			payload:    []byte{1, 2, 3, 4},
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, payload := call(t, s, ads.CmdWrite, tt.payload)
			// WRITE answers the 4-byte {Result} AoEResponseHeader.
			if len(payload) != 4 {
				t.Fatalf("payload = %d bytes, want 4", len(payload))
			}
			if got := u32At(payload, 0); got != tt.wantResult {
				t.Fatalf("result = 0x%X, want 0x%X", got, tt.wantResult)
			}
			if tt.checkTable {
				sym, err := s.Table().Get("MAIN.nCounter")
				if err != nil {
					t.Fatalf("Get: %v", err)
				}
				if !bytes.Equal(sym.Value, tt.wantValue) {
					t.Errorf("table value = %x, want %x", sym.Value, tt.wantValue)
				}
			}
		})
	}
}

func TestHandleFrameReadWrite(t *testing.T) {
	s := testServer(t)
	name := []byte("MAIN.nCounter")

	tests := []struct {
		name       string
		payload    []byte
		wantResult uint32
		wantData   []byte
		checkTable bool
		wantValue  []byte
	}{
		{
			name:       "handle by name",
			payload:    rwPayload(ads.IGrpSymHndByName, 0, 4, []byte("MAIN.byFlag")...),
			wantResult: 0,
			wantData:   u32Bytes(2),
		},
		{
			name: "value by name (counsyl-pyads read_by_name flow)",
			// READ_WRITE with the NUL-terminated name as write data
			// and the value as read data.
			payload:    rwPayload(ads.IGrpSymValByName, 0, 4, append(name, 0)...),
			wantResult: 0,
			wantData:   []byte{42, 0, 0, 0},
		},
		{
			name:       "atomic write+read by handle",
			payload:    rwPayload(ads.IGrpSymValByHnd, 1, 4, 9, 0, 0, 0),
			wantResult: 0,
			wantData:   []byte{9, 0, 0, 0}, // post-write value
			checkTable: true,
			wantValue:  []byte{9, 0, 0, 0},
		},
		{
			name:       "read/write read-only symbol",
			payload:    rwPayload(ads.IGrpSymValByHnd, 3, 2, 1, 0),
			wantResult: ads.ErrAccessDenied.Code,
		},
		{
			name:       "symbol size mismatch",
			payload:    rwPayload(ads.IGrpSymValByHnd, 1, 4, 9, 0, 0), // 3 bytes for a 4-byte symbol
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
		{
			name: "declared write size mismatch",
			payload: func() []byte {
				p := rwPayload(ads.IGrpSymValByHnd, 1, 4, 9, 0, 0, 0)
				binary.LittleEndian.PutUint32(p[12:16], 9) // declares 9, carries 4
				return p
			}(),
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
		{
			name:       "unknown index group",
			payload:    rwPayload(ads.IGrpSymReleaseHnd, 0, 4),
			wantResult: ads.ErrInvalidGroup.Code,
		},
		{
			name:       "unknown symbol by name",
			payload:    rwPayload(ads.IGrpSymValByName, 0, 4, []byte("MAIN.missing")...),
			wantResult: ads.ErrSymbolNotFound.Code,
		},
		{
			name:       "short payload",
			payload:    []byte{1, 2, 3, 4, 5, 6, 7, 8},
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, payload := call(t, s, ads.CmdReadWrite, tt.payload)
			if tt.wantResult != 0 {
				// Same 8-byte error shape as READ.
				if len(payload) != 8 {
					t.Fatalf("error payload = %d bytes, want 8", len(payload))
				}
				if got := u32At(payload, 0); got != tt.wantResult {
					t.Fatalf("result = 0x%X, want 0x%X", got, tt.wantResult)
				}
				return
			}
			if len(payload) < 8 {
				t.Fatalf("payload = %d bytes, want >= 8", len(payload))
			}
			if got := u32At(payload, 0); got != 0 {
				t.Fatalf("result = 0x%X, want 0", got)
			}
			if readLen := u32At(payload, 4); int(readLen) != len(payload)-8 {
				t.Fatalf("ReadLength = %d, want %d", readLen, len(payload)-8)
			}
			if !bytes.Equal(payload[8:], tt.wantData) {
				t.Errorf("data = %x, want %x", payload[8:], tt.wantData)
			}
			if tt.checkTable {
				sym, err := s.Table().Get("MAIN.nCounter")
				if err != nil {
					t.Fatalf("Get: %v", err)
				}
				if !bytes.Equal(sym.Value, tt.wantValue) {
					t.Errorf("table value = %x, want %x", sym.Value, tt.wantValue)
				}
			}
		})
	}
}

// TestHandleFrameReadWriteAtomicity runs concurrent writers and readers
// against one symbol: every value a reader sees must be one a writer
// actually wrote — never a torn or mixed value (roadmap S3 test list).
func TestHandleFrameReadWriteAtomicity(t *testing.T) {
	s := testServer(t)
	if _, err := s.Table().Add("MAIN.atomic", ads.DTDInt, make([]byte, 4), true); err != nil {
		t.Fatalf("Add: %v", err)
	}
	const writers, iterations = 4, 500
	const maxVal = writers * iterations // writers write 1..maxVal

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(writer int) {
			defer wg.Done()
			for i := 1; i <= iterations; i++ {
				v := uint32(writer*iterations + i)
				_, resp, err := s.HandleFrame(ads.Addr{}, reqHeader(ads.CmdReadWrite),
					rwPayload(ads.IGrpSymValByHnd, 1, 4, u32Bytes(v)...))
				if err != nil {
					t.Errorf("write %d: %v", v, err)
					return
				}
				if got := u32At(resp, 0); got != 0 {
					t.Errorf("write %d: result 0x%X", v, got)
					return
				}
			}
		}(w)
	}

	stop := make(chan struct{})
	readErr := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				readErr <- nil
				return
			default:
			}
			_, resp, err := s.HandleFrame(ads.Addr{}, reqHeader(ads.CmdRead),
				readPayload(ads.IGrpSymValByHnd, 1, 4))
			if err != nil {
				readErr <- err
				return
			}
			if got := u32At(resp, 0); got != 0 {
				readErr <- fmt.Errorf("read: result 0x%X", got)
				return
			}
			// 0 is the initial value; anything above maxVal would be
			// a torn or mixed write.
			if v := u32At(resp, 8); v > maxVal {
				readErr <- fmt.Errorf("read: unexpected value %d (torn write?)", v)
				return
			}
		}
	}()

	wg.Wait()
	close(stop)
	if err := <-readErr; err != nil {
		t.Fatal(err)
	}
}
