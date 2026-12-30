package server_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sync"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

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
			wantData:   append(u32Bytes(symbol.DINT), u32Bytes(4)...), // {DataType, Size}
		},
		{
			name:       "symbol info clamped to requested size",
			payload:    readPayload(ads.IGrpSymInfoByName, 0, 4, name...),
			wantResult: 0,
			wantData:   u32Bytes(symbol.DINT), // DataType only
		},
		{
			// Variable-size symbols report buffer length.
			name:       "symbol info, variable-size STRING reports buffer size",
			payload:    readPayload(ads.IGrpSymInfoByName, 0, 8, []byte("MAIN.greeting")...),
			wantResult: 0,
			wantData:   append(u32Bytes(symbol.STRING), u32Bytes(7)...),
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
			// READ errors use the 8-byte error shape.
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
				entries, err := symbol.ParseSymbolEntries(data)
				if err != nil {
					t.Fatalf("ParseSymbolEntries: %v", err)
				}
				if len(entries) != 1 || entries[0].Name != "MAIN.nCounter" ||
					entries[0].DataType != symbol.DINT || entries[0].Size != 4 {
					t.Errorf("entries = %+v", entries)
				}
			case ads.IGrpSymUploadInfo:
				count, size := u32At(data, 0), u32At(data, 4)
				if count != 5 || size == 0 {
					t.Errorf("upload info = {%d, %d}, want {5, >0}", count, size)
				}
				// The advertised blob size must match the upload read.
				_, up := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymUpload, 0, size))
				entries, err := symbol.ParseSymbolEntries(up[8:])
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
			name: "symbol info by name (AdsSyncReadWriteReqEx2 flow)",
			// Data checked below via ParseSymbolEntries.
			payload: rwPayload(ads.IGrpSymInfoByNameEx, 0, 64, append(name, 0)...),
		},
		{
			name:       "symbol info by name, unknown symbol",
			payload:    rwPayload(ads.IGrpSymInfoByNameEx, 0, 64, append([]byte("MAIN.missing"), 0)...),
			wantResult: ads.ErrSymbolNotFound.Code,
		},
		{
			name:       "symbol info by name, empty name",
			payload:    rwPayload(ads.IGrpSymInfoByNameEx, 0, 64),
			wantResult: ads.ErrDeviceInvalidParam.Code,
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
			if tt.wantData != nil && !bytes.Equal(payload[8:], tt.wantData) {
				t.Errorf("data = %x, want %x", payload[8:], tt.wantData)
			}
			// Cross-check for the blob-shaped groups.
			if u32At(tt.payload, 0) == ads.IGrpSymInfoByNameEx {
				entries, err := symbol.ParseSymbolEntries(payload[8:])
				if err != nil {
					t.Fatalf("ParseSymbolEntries: %v", err)
				}
				if len(entries) != 1 || entries[0].Name != "MAIN.nCounter" ||
					entries[0].DataType != symbol.DINT || entries[0].Size != 4 {
					t.Errorf("entries = %+v", entries)
				}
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

// TestHandleFrameReadWriteAtomicity: no torn writes.
func TestHandleFrameReadWriteAtomicity(t *testing.T) {
	s := testServer(t)
	if _, err := s.Table().Add("MAIN.atomic", symbol.DINT, make([]byte, 4), true); err != nil {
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
				_, resp, err := s.HandleFrame(ads.Address{}, reqHeader(ads.CmdReadWrite),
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
			_, resp, err := s.HandleFrame(ads.Address{}, reqHeader(ads.CmdRead),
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
