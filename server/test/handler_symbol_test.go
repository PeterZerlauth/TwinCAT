package server_test

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/server"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

func TestHandleFrameDownload(t *testing.T) {
	// Two new symbols land on handles 6 and 7.
	dlBlob := append(dlEntry("MAIN.dlInt", "DINT", symbol.DINT, 4, 0, 0),
		dlEntry("MAIN.dlRO", "WORD", symbol.WORD, 2, symbol.SymFlagReadOnly, 0)...)

	// download issues one CMD_WRITE with the blob.
	download := func(t *testing.T, s *server.Server, blob []byte) uint32 {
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
		if sym.Handle != 6 || sym.DataType != symbol.DINT || !sym.Writable ||
			sym.Flags != 0 || !bytes.Equal(sym.Value, make([]byte, 4)) {
			t.Errorf("dlInt = %+v, want handle 6, DINT, writable, zeroed 4 bytes", sym)
		}
		sym, err = s.Table().Get("MAIN.dlRO")
		if err != nil {
			t.Fatalf("Get dlRO: %v", err)
		}
		if sym.Handle != 7 || sym.DataType != symbol.WORD || sym.Writable ||
			sym.Flags&symbol.SymFlagReadOnly == 0 || !bytes.Equal(sym.Value, make([]byte, 2)) {
			t.Errorf("dlRO = %+v, want handle 7, WORD, read-only, zeroed 2 bytes", sym)
		}

		// The new symbols work through the regular paths.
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
		// Set a value, then download the same blob.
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
		ro := dlEntry("MAIN.dlRO", "WORD", symbol.WORD, 2, symbol.SymFlagReadOnly, 0)
		if got := download(t, s, ro); got != 0 {
			t.Fatalf("result = 0x%X, want 0", got)
		}
		rw := dlEntry("MAIN.dlRO", "WORD", symbol.WORD, 2, 0, 0)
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
		if got := download(t, s, dlEntry("MAIN.dlInt", "DINT", symbol.DINT, 4, 0, 0)); got != 0 {
			t.Fatalf("result = 0x%X, want 0", got)
		}
		_, p := call(t, s, ads.CmdWrite, readPayload(ads.IGrpSymValByHnd, 6, 4, 7, 0, 0, 0))
		if got := u32At(p, 0); got != 0 {
			t.Fatalf("value write: result = 0x%X", got)
		}
		// Same name, narrower type: value re-zeroed.
		if got := download(t, s, dlEntry("MAIN.dlInt", "INT", symbol.INT, 2, 0, 0)); got != 0 {
			t.Fatalf("re-download: result = 0x%X", got)
		}
		sym, err := s.Table().Get("MAIN.dlInt")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if sym.Handle != 6 || sym.DataType != symbol.INT ||
			!bytes.Equal(sym.Value, make([]byte, 2)) {
			t.Errorf("dlInt = %+v, want handle 6, INT, re-zeroed 2 bytes", sym)
		}
	})

	t.Run("invalid blob registers nothing", func(t *testing.T) {
		good := dlEntry("MAIN.ok", "DINT", symbol.DINT, 4, 0, 0)
		for _, tc := range []struct {
			name string
			bad  []byte
		}{
			{"unsupported type", dlEntry("MAIN.bad", "VOID", symbol.VOID, 1, 0, 0)},
			{"size mismatch", dlEntry("MAIN.bad", "DINT", symbol.DINT, 8, 0, 0)},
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

// TestHandleFrameBigType drives BIGTYPE symbols.
func TestHandleFrameBigType(t *testing.T) {
	s := server.NewServer("TESTSERVER", 851)
	tbl := s.Table()
	if _, err := tbl.Add("MAIN.pt", symbol.BIGTYPE, []byte{1, 2, 3, 4}, true); err != nil {
		t.Fatalf("Add pt: %v", err)
	}
	if _, err := tbl.Add("MAIN.roPt", symbol.BIGTYPE, []byte{0xAA, 0xBB}, false); err != nil {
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
		if got := u32At(p, 8); got != symbol.BIGTYPE {
			t.Errorf("info DataType = 0x%X, want 0x41", got)
		}
		if got := u32At(p, 12); got != 4 {
			t.Errorf("info Size = %d, want 4", got)
		}

		// The upload blob carries the BIGTYPE entries.
		_, p = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymUploadInfo, 0, 8))
		count, size := u32At(p, 8), u32At(p, 12)
		if count != 2 || size == 0 {
			t.Fatalf("upload info = {%d, %d}, want {2, >0}", count, size)
		}
		_, up := call(t, s, ads.CmdRead, readPayload(ads.IGrpSymUpload, 0, size))
		entries, err := symbol.ParseSymbolEntries(up[8:])
		if err != nil {
			t.Fatalf("upload blob: %v", err)
		}
		if len(entries) != 2 || entries[0].DataType != symbol.BIGTYPE ||
			entries[0].Type != "BIGTYPE" || entries[0].Size != 4 || entries[1].Size != 2 {
			t.Errorf("upload entries = %+v, want BIGTYPE 4/2", entries)
		}
	})

	t.Run("download defines a BIGTYPE symbol", func(t *testing.T) {
		blob := dlEntry("MAIN.dlPt", "BIGTYPE", symbol.BIGTYPE, 6, 0, 0)
		_, p := call(t, s, ads.CmdWrite,
			readPayload(ads.IGrpSymDownload, 0, uint32(len(blob)), blob...))
		if got := u32At(p, 0); got != 0 {
			t.Fatalf("download result = 0x%X, want 0", got)
		}
		sym, err := tbl.Get("MAIN.dlPt")
		if err != nil {
			t.Fatalf("Get dlPt: %v", err)
		}
		if sym.Handle != 3 || sym.DataType != symbol.BIGTYPE || !sym.Writable ||
			!bytes.Equal(sym.Value, make([]byte, 6)) {
			t.Errorf("dlPt = %+v, want handle 3, BIGTYPE, writable, zeroed 6 bytes", sym)
		}
		_, p = call(t, s, ads.CmdRead, readPayload(ads.IGrpSymValByHnd, 3, 6))
		if data := p[8:]; !bytes.Equal(data, make([]byte, 6)) {
			t.Errorf("downloaded read data = %x, want zeroed", data)
		}
	})
}
