package server_test

import (
	"encoding/binary"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// testServer builds a server with a fixed symbol layout.
func testServer(t *testing.T) *server.Server {
	t.Helper()
	s := server.NewServer("TESTSERVER", 851)
	tbl := s.Table()
	if _, err := tbl.Add("MAIN.nCounter", symbol.DINT, []byte{42, 0, 0, 0}, true); err != nil {
		t.Fatalf("Add nCounter: %v", err)
	}
	if _, err := tbl.Add("MAIN.byFlag", symbol.BOOL, []byte{1}, true); err != nil {
		t.Fatalf("Add byFlag: %v", err)
	}
	if _, err := tbl.Add("MAIN.roConst", symbol.WORD, []byte{0x02, 0x01}, false); err != nil {
		t.Fatalf("Add roConst: %v", err)
	}
	if _, err := tbl.Add("MAIN.greeting", symbol.STRING, []byte("hello\x00\x00"), true); err != nil {
		t.Fatalf("Add greeting: %v", err)
	}
	if _, err := tbl.Add("MAIN.wname", symbol.WSTRING, []byte{0x68, 0x00, 0x69, 0x00, 0x00, 0x00}, true); err != nil {
		t.Fatalf("Add wname: %v", err)
	}
	return s
}

// readPayload builds a CmdRead/CmdWrite request.
func readPayload(igrp, iofs, size uint32, tail ...byte) []byte {
	p := make([]byte, 12, 12+len(tail))
	binary.LittleEndian.PutUint32(p[0:4], igrp)
	binary.LittleEndian.PutUint32(p[4:8], iofs)
	binary.LittleEndian.PutUint32(p[8:12], size)
	return append(p, tail...)
}

// rwPayload builds a CmdReadWrite request.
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

// dlEntry builds one AdsSymbolEntry record.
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

// reqHeader builds a request header.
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

// call dispatches one request and fails on error.
func call(t *testing.T, s *server.Server, cmdId uint16, payload []byte) (ads.Header, []byte) {
	t.Helper()
	hdr, resp, err := s.HandleFrame(ads.Address{}, reqHeader(cmdId), payload)
	if err != nil {
		t.Fatalf("HandleFrame: %v", err)
	}
	return hdr, resp
}

func TestHandleFrameHeaderContract(t *testing.T) {
	s := testServer(t)
	hdr, payload := call(t, s, ads.CmdReadState, nil)

	// Target and source are swapped.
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
	// Placeholder version triple.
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

	// server.State >= 20 is rejected.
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
	// Unknown commands answer a 4-byte error result.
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
