package server

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sync"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// testServer builds a server with a fixed symbol layout (AMS port 851,
// the port the router-facing tests register and address):
// handle 1 MAIN.nCounter (DINT, writable, 42),
// handle 2 MAIN.byFlag   (BOOL, writable, true),
// handle 3 MAIN.roConst  (WORD, read-only, 0x0102),
// handle 4 MAIN.greeting (STRING(6), writable, "hello"),
// handle 5 MAIN.wname    (WSTRING(2), writable, "hi").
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
	if _, err := tbl.Add("MAIN.greeting", ads.DTString, []byte("hello\x00\x00"), true); err != nil {
		t.Fatalf("Add greeting: %v", err)
	}
	if _, err := tbl.Add("MAIN.wname", ads.DTWString, []byte{0x68, 0x00, 0x69, 0x00, 0x00, 0x00}, true); err != nil {
		t.Fatalf("Add wname: %v", err)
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

// dlEntry builds one AdsSymbolEntry record for a symbol download blob
// (the 0xF00A request / 0xF00B upload encoding): a 30-byte header
// (6 x u32 + 3 x u16) followed by the NUL-terminated name, type and
// comment strings; the declared lengths exclude the NUL. The buffer's
// zero fill doubles as the three terminators (comment length stays 0).
func dlEntry(name, typ string, dataType, size, flags, iOffset uint32) []byte {
	nb, tb := []byte(name), []byte(typ)
	b := make([]byte, 30+len(nb)+len(tb)+3)
	binary.LittleEndian.PutUint32(b[0:4], uint32(len(b)))      // EntryLength
	binary.LittleEndian.PutUint32(b[4:8], ads.IGrpSymValByHnd) // IGroup
	binary.LittleEndian.PutUint32(b[8:12], iOffset)            // IOffset
	binary.LittleEndian.PutUint32(b[12:16], size)              // Size
	binary.LittleEndian.PutUint32(b[16:20], dataType)          // DataType
	binary.LittleEndian.PutUint32(b[20:24], flags)             // Flags
	binary.LittleEndian.PutUint16(b[24:26], uint16(len(nb)))   // name length
	binary.LittleEndian.PutUint16(b[26:28], uint16(len(tb)))   // type length
	copy(b[30:], nb)
	copy(b[30+len(nb)+1:], tb)
	return b
}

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
			name:       "symbol info by name",
			payload:    readPayload(ads.IGrpSymInfoByName, 0, 8, name...),
			wantResult: 0,
			wantData:   append(u32Bytes(ads.DTDInt), u32Bytes(4)...), // {DataType, Size}
		},
		{
			name:       "symbol info clamped to requested size",
			payload:    readPayload(ads.IGrpSymInfoByName, 0, 4, name...),
			wantResult: 0,
			wantData:   u32Bytes(ads.DTDInt), // DataType only
		},
		{
			// Variable-size symbols report their buffer length, not 0:
			// MAIN.greeting is STRING(6) — a 7-byte NUL-terminated buffer.
			name:       "symbol info, variable-size STRING reports buffer size",
			payload:    readPayload(ads.IGrpSymInfoByName, 0, 8, []byte("MAIN.greeting")...),
			wantResult: 0,
			wantData:   append(u32Bytes(ads.DTString), u32Bytes(7)...),
		},
		{
			name:       "symbol info, unknown symbol",
			payload:    readPayload(ads.IGrpSymInfoByName, 0, 8, []byte("MAIN.missing")...),
			wantResult: ads.ErrSymbolNotFound.Code,
		},
		{
			name:       "symbol info, empty name",
			payload:    readPayload(ads.IGrpSymInfoByName, 0, 8),
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
		{
			name:       "symbol version",
			payload:    readPayload(ads.IGrpSymVersion, 0, 4, name...),
			wantResult: 0,
			wantData:   u32Bytes(1), // v1: every symbol is version 1
		},
		{
			name:       "symbol version, unknown symbol",
			payload:    readPayload(ads.IGrpSymVersion, 0, 4, []byte("MAIN.missing")...),
			wantResult: ads.ErrSymbolNotFound.Code,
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
				if count != 5 || size == 0 {
					t.Errorf("upload info = {%d, %d}, want {5, >0}", count, size)
				}
				// The advertised blob size must match the upload read.
				_, up := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymUpload, 0, size))
				entries, err := ads.ParseSymbolEntries(up[8:])
				if err != nil {
					t.Fatalf("upload blob: %v", err)
				}
				if len(entries) != 5 || uint32(len(up)-8) != size {
					t.Errorf("upload blob = %d entries/%d bytes, want 5/%d", len(entries), len(up)-8, size)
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
			name: "write by name",
			payload: func() []byte {
				n := []byte("MAIN.nCounter\x00\x07\x00\x00\x00")
				return readPayload(ads.IGrpSymValByName, 0, uint32(len(n)), n...)
			}(),
			wantResult: 0,
			checkTable: true,
			wantValue:  []byte{7, 0, 0, 0},
		},
		{
			name: "write by name, wrong value size",
			payload: func() []byte {
				n := []byte("MAIN.nCounter\x00\x01\x02")
				return readPayload(ads.IGrpSymValByName, 0, uint32(len(n)), n...)
			}(),
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
		{
			name: "write by name, read-only symbol",
			payload: func() []byte {
				n := []byte("MAIN.roConst\x00\x01\x00")
				return readPayload(ads.IGrpSymValByName, 0, uint32(len(n)), n...)
			}(),
			wantResult: ads.ErrAccessDenied.Code,
		},
		{
			name: "write by name, unknown symbol",
			payload: func() []byte {
				n := []byte("MAIN.missing\x00\x01")
				return readPayload(ads.IGrpSymValByName, 0, uint32(len(n)), n...)
			}(),
			wantResult: ads.ErrSymbolNotFound.Code,
		},
		{
			name: "write by name, empty name",
			payload: func() []byte {
				n := []byte("\x00\x01")
				return readPayload(ads.IGrpSymValByName, 0, uint32(len(n)), n...)
			}(),
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
		{
			name: "write by name, missing NUL after name",
			payload: func() []byte {
				n := []byte("MAIN.nCounter")
				return readPayload(ads.IGrpSymValByName, 0, uint32(len(n)), n...)
			}(),
			wantResult: ads.ErrDeviceInvalidParam.Code,
		},
		{
			name:       "unknown index group",
			payload:    readPayload(0xF999, 0, 1, 0),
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

func TestHandleFrameDownload(t *testing.T) {
	// Two new symbols: a writable DINT and a read-only WORD. Handles are
	// assigned in insertion order, so on top of testServer's five they
	// land on 6 and 7.
	dlBlob := append(dlEntry("MAIN.dlInt", "DINT", ads.DTDInt, 4, 0, 0),
		dlEntry("MAIN.dlRO", "WORD", ads.DTWord, 2, ads.SymFlagReadOnly, 0)...)

	// download issues one CMD_WRITE with the blob and checks the result.
	download := func(t *testing.T, s *Server, blob []byte) uint32 {
		t.Helper()
		_, payload := call(t, s, ads.CmdWrite,
			readPayload(ads.IGrpSymDownload, 0, uint32(len(blob)), blob...))
		if len(payload) != 4 {
			t.Fatalf("payload = %d bytes, want 4", len(payload))
		}
		return u32At(payload, 0)
	}

	t.Run("register new symbols", func(t *testing.T) {
		s := testServer(t)
		if got := download(t, s, dlBlob); got != 0 {
			t.Fatalf("result = 0x%X, want 0", got)
		}
		sym, err := s.Table().Get("MAIN.dlInt")
		if err != nil {
			t.Fatalf("Get dlInt: %v", err)
		}
		if sym.Handle != 6 || sym.DataType != ads.DTDInt || !sym.Writable ||
			sym.Flags != 0 || !bytes.Equal(sym.Value, make([]byte, 4)) {
			t.Errorf("dlInt = %+v, want handle 6, DINT, writable, zeroed 4 bytes", sym)
		}
		sym, err = s.Table().Get("MAIN.dlRO")
		if err != nil {
			t.Fatalf("Get dlRO: %v", err)
		}
		if sym.Handle != 7 || sym.DataType != ads.DTWord || sym.Writable ||
			sym.Flags&ads.SymFlagReadOnly == 0 || !bytes.Equal(sym.Value, make([]byte, 2)) {
			t.Errorf("dlRO = %+v, want handle 7, WORD, read-only, zeroed 2 bytes", sym)
		}

		// The new symbols are usable through the regular paths: resolve
		// by name, read by handle, and the upload info grows.
		_, p := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymHndByName, 0, 4, []byte("MAIN.dlInt")...))
		if got := u32At(p, 8); got != 6 {
			t.Errorf("handle by name = %d, want 6", got)
		}
		_, p = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 6, 4))
		if got := u32At(p, 0); got != 0 {
			t.Errorf("read by handle result = 0x%X, want 0", got)
		} else if data := p[8:]; !bytes.Equal(data, make([]byte, 4)) {
			t.Errorf("read by handle data = %x, want zeroed", data)
		}
		_, p = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymUploadInfo, 0, 8))
		if got := u32At(p, 8); got != 7 {
			t.Errorf("upload count = %d, want 7", got)
		}
	})

	t.Run("re-download is idempotent and keeps values", func(t *testing.T) {
		s := testServer(t)
		if got := download(t, s, dlBlob); got != 0 {
			t.Fatalf("first download: result = 0x%X", got)
		}
		// Set a value through the handle, then download the same blob.
		_, p := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 4, 7, 0, 0, 0))
		if got := u32At(p, 0); got != 0 {
			t.Fatalf("value write: result = 0x%X", got)
		}
		if got := download(t, s, dlBlob); got != 0 {
			t.Fatalf("second download: result = 0x%X", got)
		}
		sym, err := s.Table().Get("MAIN.dlInt")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if sym.Handle != 6 || !bytes.Equal(sym.Value, []byte{7, 0, 0, 0}) {
			t.Errorf("dlInt = %+v, want handle 6 and the value kept", sym)
		}
		_, p = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymUploadInfo, 0, 8))
		if got := u32At(p, 8); got != 7 {
			t.Errorf("upload count = %d, want 7 (no duplicate registration)", got)
		}
	})

	t.Run("update in place flips writability", func(t *testing.T) {
		s := testServer(t)
		ro := dlEntry("MAIN.dlRO", "WORD", ads.DTWord, 2, ads.SymFlagReadOnly, 0)
		if got := download(t, s, ro); got != 0 {
			t.Fatalf("result = 0x%X, want 0", got)
		}
		rw := dlEntry("MAIN.dlRO", "WORD", ads.DTWord, 2, 0, 0)
		if got := download(t, s, rw); got != 0 {
			t.Fatalf("re-download: result = 0x%X", got)
		}
		sym, err := s.Table().Get("MAIN.dlRO")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if sym.Handle != 6 || !sym.Writable || sym.Flags != 0 {
			t.Errorf("dlRO = %+v, want handle 6, writable, flags cleared", sym)
		}
		// And the table invariant holds: a write is now accepted.
		_, p := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 2, 1, 0))
		if got := u32At(p, 0); got != 0 {
			t.Errorf("write after re-download: result = 0x%X, want 0", got)
		}
	})

	t.Run("size change re-zeroes the value", func(t *testing.T) {
		s := testServer(t)
		if got := download(t, s, dlEntry("MAIN.dlInt", "DINT", ads.DTDInt, 4, 0, 0)); got != 0 {
			t.Fatalf("result = 0x%X, want 0", got)
		}
		_, p := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 4, 7, 0, 0, 0))
		if got := u32At(p, 0); got != 0 {
			t.Fatalf("value write: result = 0x%X", got)
		}
		// Same name, narrower type: the handle stays, the value is
		// re-zeroed at the new size.
		if got := download(t, s, dlEntry("MAIN.dlInt", "INT", ads.DTInt, 2, 0, 0)); got != 0 {
			t.Fatalf("re-download: result = 0x%X", got)
		}
		sym, err := s.Table().Get("MAIN.dlInt")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if sym.Handle != 6 || sym.DataType != ads.DTInt ||
			!bytes.Equal(sym.Value, make([]byte, 2)) {
			t.Errorf("dlInt = %+v, want handle 6, INT, re-zeroed 2 bytes", sym)
		}
	})

	t.Run("invalid blob registers nothing", func(t *testing.T) {
		good := dlEntry("MAIN.ok", "DINT", ads.DTDInt, 4, 0, 0)
		for _, tc := range []struct {
			name string
			bad  []byte
		}{
			{"unsupported type", dlEntry("MAIN.bad", "VOID", ads.DTVoid, 1, 0, 0)},
			{"size mismatch", dlEntry("MAIN.bad", "DINT", ads.DTDInt, 8, 0, 0)},
			{"empty name", dlEntry("", "", 0, 0, 0, 0)},
			{"malformed", []byte{1, 2}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := testServer(t)
				// The good entry comes first: the whole blob must be a
				// no-op, not a partial registration.
				if got := download(t, s, append(append([]byte{}, good...), tc.bad...)); got != ads.ErrDeviceInvalidParam.Code {
					t.Fatalf("result = 0x%X, want 0x%X", got, ads.ErrDeviceInvalidParam.Code)
				}
				if _, err := s.Table().Get("MAIN.ok"); err == nil {
					t.Error("MAIN.ok registered despite the failed download")
				}
				if _, err := s.Table().Get("MAIN.bad"); err == nil {
					t.Error("MAIN.bad registered despite the failed download")
				}
			})
		}
	})

	t.Run("empty blob is a no-op", func(t *testing.T) {
		s := testServer(t)
		if got := download(t, s, nil); got != 0 {
			t.Fatalf("result = 0x%X, want 0", got)
		}
		if s.Table().Len() != 5 {
			t.Errorf("table length = %d, want 5", s.Table().Len())
		}
	})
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

// TestHandleFrameBigType drives BIGTYPE (struct/array/user-defined)
// symbols end-to-end through the handler: reads return the raw memory
// image, writes enforce the exact-size rule, READ_WRITE round-trips the
// bytes, 0xF007 reports the buffer size, the upload blob carries the
// BIGTYPE type name, and a download blob may define BIGTYPE symbols. It
// uses its own fixture — testServer's layout is pinned by the upload-info
// count assertion above.
func TestHandleFrameBigType(t *testing.T) {
	s := NewServer("TESTSERVER", 851)
	tbl := s.Table()
	if _, err := tbl.Add("MAIN.pt", ads.DTBigType, []byte{1, 2, 3, 4}, true); err != nil {
		t.Fatalf("Add pt: %v", err)
	}
	if _, err := tbl.Add("MAIN.roPt", ads.DTBigType, []byte{0xAA, 0xBB}, false); err != nil {
		t.Fatalf("Add roPt: %v", err)
	}
	ptName := []byte("MAIN.pt")

	t.Run("read by name and handle", func(t *testing.T) {
		_, p := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByName, 0, 4, ptName...))
		if got := u32At(p, 0); got != 0 {
			t.Fatalf("read by name result = 0x%X, want 0", got)
		}
		if data := p[8:]; !bytes.Equal(data, []byte{1, 2, 3, 4}) {
			t.Errorf("read by name data = %x, want 01020304", data)
		}
		// Clamped to the requested size.
		_, p = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByName, 0, 2, ptName...))
		if data := p[8:]; !bytes.Equal(data, []byte{1, 2}) {
			t.Errorf("clamped data = %x, want 0102", data)
		}
		_, p = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 1, 4))
		if data := p[8:]; !bytes.Equal(data, []byte{1, 2, 3, 4}) {
			t.Errorf("read by handle data = %x, want 01020304", data)
		}
	})

	t.Run("write enforces exact size and writability", func(t *testing.T) {
		_, p := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 1, 4, 5, 6, 7, 8))
		if got := u32At(p, 0); got != 0 {
			t.Fatalf("write result = 0x%X, want 0", got)
		}
		sym, err := tbl.Get("MAIN.pt")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if !bytes.Equal(sym.Value, []byte{5, 6, 7, 8}) {
			t.Errorf("table value = %x, want 05060708", sym.Value)
		}
		_, p = call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 1, 3, 1, 2, 3))
		if got := u32At(p, 0); got != ads.ErrDeviceInvalidParam.Code {
			t.Errorf("wrong-size write result = 0x%X, want 0x%X", got, ads.ErrDeviceInvalidParam.Code)
		}
		_, p = call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 2, 2, 1, 2))
		if got := u32At(p, 0); got != ads.ErrAccessDenied.Code {
			t.Errorf("read-only write result = 0x%X, want 0x%X", got, ads.ErrAccessDenied.Code)
		}
	})

	t.Run("read-write round-trips the bytes", func(t *testing.T) {
		_, p := call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSymValByHnd, 1, 4, 9, 9, 9, 9))
		if got := u32At(p, 0); got != 0 {
			t.Fatalf("read-write result = 0x%X, want 0", got)
		}
		if data := p[8:]; !bytes.Equal(data, []byte{9, 9, 9, 9}) {
			t.Errorf("read-write data = %x, want 09090909 (post-write value)", data)
		}
		_, p = call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpSymValByHnd, 2, 2, 1, 2))
		if got := u32At(p, 0); got != ads.ErrAccessDenied.Code {
			t.Errorf("read-only read-write result = 0x%X, want 0x%X", got, ads.ErrAccessDenied.Code)
		}
	})

	t.Run("metadata and upload report BIGTYPE", func(t *testing.T) {
		// 0xF007: data type 0x41 and the buffer size.
		_, p := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymInfoByName, 0, 8, ptName...))
		if got := u32At(p, 0); got != 0 {
			t.Fatalf("info result = 0x%X, want 0", got)
		}
		if got := u32At(p, 8); got != ads.DTBigType {
			t.Errorf("info DataType = 0x%X, want 0x41", got)
		}
		if got := u32At(p, 12); got != 4 {
			t.Errorf("info Size = %d, want 4", got)
		}

		// The upload blob carries the BIGTYPE entries at their sizes.
		_, p = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymUploadInfo, 0, 8))
		count, size := u32At(p, 8), u32At(p, 12)
		if count != 2 || size == 0 {
			t.Fatalf("upload info = {%d, %d}, want {2, >0}", count, size)
		}
		_, up := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymUpload, 0, size))
		entries, err := ads.ParseSymbolEntries(up[8:])
		if err != nil {
			t.Fatalf("upload blob: %v", err)
		}
		if len(entries) != 2 || entries[0].DataType != ads.DTBigType ||
			entries[0].Type != "BIGTYPE" || entries[0].Size != 4 || entries[1].Size != 2 {
			t.Errorf("upload entries = %+v, want BIGTYPE 4/2", entries)
		}
	})

	t.Run("download defines a BIGTYPE symbol", func(t *testing.T) {
		blob := dlEntry("MAIN.dlPt", "BIGTYPE", ads.DTBigType, 6, 0, 0)
		_, p := call(t, s, ads.CmdWrite,
			readPayload(ads.IGrpSymDownload, 0, uint32(len(blob)), blob...))
		if got := u32At(p, 0); got != 0 {
			t.Fatalf("download result = 0x%X, want 0", got)
		}
		sym, err := tbl.Get("MAIN.dlPt")
		if err != nil {
			t.Fatalf("Get dlPt: %v", err)
		}
		if sym.Handle != 3 || sym.DataType != ads.DTBigType || !sym.Writable ||
			!bytes.Equal(sym.Value, make([]byte, 6)) {
			t.Errorf("dlPt = %+v, want handle 3, BIGTYPE, writable, zeroed 6 bytes", sym)
		}
		_, p = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 3, 6))
		if data := p[8:]; !bytes.Equal(data, make([]byte, 6)) {
			t.Errorf("downloaded read data = %x, want zeroed", data)
		}
	})
}
