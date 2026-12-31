package server

import (
	"encoding/binary"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Shared scaffolding for the white-box server tests.
// Mirrors server/test/helpers for the black-box package.

// testServer builds a server with a fixed symbol layout.
func testServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer("TESTSERVER", 851)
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

func u32At(b []byte, off int) uint32 { return binary.LittleEndian.Uint32(b[off : off+4]) }

func u16At(b []byte, off int) uint16 { return binary.LittleEndian.Uint16(b[off : off+2]) }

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
func call(t *testing.T, s *Server, cmdId uint16, payload []byte) (ads.Header, []byte) {
	t.Helper()
	hdr, resp, err := s.HandleFrame(ads.Address{}, reqHeader(cmdId), payload)
	if err != nil {
		t.Fatalf("HandleFrame: %v", err)
	}
	return hdr, resp
}

// readData extracts the read data of a successful
// READ/READ_WRITE response and fails on an error code.
func readData(t *testing.T, resp []byte) []byte {
	t.Helper()
	if code := u32At(resp, 0); code != 0 {
		t.Fatalf("result = 0x%X, want 0", code)
	}
	n := u32At(resp, 4)
	if int(n) != len(resp)-8 {
		t.Fatalf("ReadLength = %d, data carries %d bytes", n, len(resp)-8)
	}
	return resp[8:]
}
