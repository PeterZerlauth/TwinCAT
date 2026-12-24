package client

import (
	"encoding/binary"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// BenchmarkClientReleaseHandle measures allocation rate for ReleaseHandle operations.
// ReleaseHandle builds its 4-byte write data with make([]byte, 4) (symbol.go).
func BenchmarkClientReleaseHandle(b *testing.B) {
	handle := uint32(1)
	data := make([]byte, 4)
	binary.LittleEndian.PutUint32(data, handle)
	for i := 0; i < b.N; i++ {
		d := make([]byte, 4)
		copy(d, data)
		// Build payload with the write-data buffer bytes
		p := readPayload(ads.IGrpSymReleaseHnd, 0, 4, d[0], d[1], d[2], d[3])
		c, err := Dial("127.0.0.1")
		if err != nil {
			b.Fatalf("Dial: %v", err)
		}
		_, _, err = c.request(ads.Addr{}, ads.CmdWrite, p)
		if err != nil {
			b.Fatalf("request: %v", err)
		}
		c.Close()
	}
}

// readPayload builds a CmdRead request payload: the 12-byte
// AoERequestHeader plus an optional tail (the symbol name for the
// name-based index groups).
func readPayload(igrp, iofs, size uint32, tail ...byte) []byte {
	p := make([]byte, 12, 12+len(tail))
	binary.LittleEndian.PutUint32(p[0:4], igrp)
	binary.LittleEndian.PutUint32(p[4:8], iofs)
	binary.LittleEndian.PutUint32(p[8:12], size)
	return append(p, tail...)
}

// BenchmarkClientReadByName measures allocation rate for ReadByName operations.
func BenchmarkClientReadByName(b *testing.B) {
	name := []byte("MAIN.nCounter")
	payload := readPayload(ads.IGrpSymValByName, 0, 4, name...)
	for i := 0; i < b.N; i++ {
		c, err := Dial("127.0.0.1")
		if err != nil {
			b.Fatalf("Dial: %v", err)
		}
		_, _, err = c.request(ads.Addr{}, ads.CmdRead, payload)
		if err != nil {
			b.Fatalf("request: %v", err)
		}
		c.Close()
	}
}

// BenchmarkClientWriteByHandle measures allocation rate for WriteByHandle operations.
func BenchmarkClientWriteByHandle(b *testing.B) {
	data := []byte{42, 0, 0, 0}
	payload := readPayload(ads.IGrpSymValByHnd, 1, 4, data...)
	for i := 0; i < b.N; i++ {
		c, err := Dial("127.0.0.1")
		if err != nil {
			b.Fatalf("Dial: %v", err)
		}
		_, _, err = c.request(ads.Addr{}, ads.CmdWrite, payload)
		if err != nil {
			b.Fatalf("request: %v", err)
		}
		c.Close()
	}
}
