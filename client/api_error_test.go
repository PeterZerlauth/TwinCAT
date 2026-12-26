package client

import (
	"encoding/binary"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// --- error paths

// headerErr is a router-level header error.
func headerErr(code uint32) *fakeResp { return &fakeResp{code: code} }

func TestReadErrorPaths(t *testing.T) {
	// A header-level not-found clears the cache.
	c := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return headerErr(uint32(ads.ErrSymbolNotFound.Code))
		}
		return nil
	})
	if _, err := c.ReadByHandle(1, 4); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadByHandle header error = %v, want ErrSymbolNotFound", err)
	}

	// Short response: parse error.
	short := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: []byte{1, 2, 3, 4}}
		}
		return nil
	})
	if _, err := short.ReadRaw(ads.IGrpSymValByHnd, 1, 4); err == nil {
		t.Error("Read with a short response should fail")
	}

	// Oversized response: ErrInvalidSize.
	big := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4, 5})}
		}
		return nil
	})
	if _, err := big.ReadRaw(ads.IGrpSymValByHnd, 1, 4); !errors.Is(err, ads.ErrInvalidSize) {
		t.Errorf("Read oversized = %v, want ErrInvalidSize", err)
	}

	// A not-found invalidates the cached name.
	var lookups int32
	nf := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			atomic.AddInt32(&lookups, 1)
			return &fakeResp{payload: readDataPayload(u32LE(3))}
		case ads.IGrpSymValByName:
			return headerErr(uint32(ads.ErrSymbolNotFound.Code))
		}
		return nil
	})
	if h, err := nf.CreateVariableHandle("MAIN.gone"); err != nil || h != 3 {
		t.Fatalf("CreateVariableHandle = %d, %v; want 3", h, err)
	}
	if _, err := nf.ReadByName("MAIN.gone", 4); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadByName header error = %v, want ErrSymbolNotFound", err)
	}
	if h, err := nf.CreateVariableHandle("MAIN.gone"); err != nil || h != 3 {
		t.Errorf("CreateVariableHandle after invalidation = %d, %v; want 3 (re-resolved)", h, err)
	}
	if atomic.LoadInt32(&lookups) != 2 {
		t.Errorf("handle lookups on the wire = %d, want 2 (cache invalidated)", lookups)
	}

	// ReadByName: short response, parse error.
	p := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: []byte{1, 2, 3, 4}}
		}
		return nil
	})
	if _, err := p.ReadByName("MAIN.n", 4); err == nil {
		t.Error("ReadByName with a short response should fail")
	}

	blob := symEntryBlob("MAIN.n", "DINT", 2, 4, ads.DTDInt)

	// The info fetch fails.
	iErr := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return headerErr(uint32(ads.ErrSymbolNotFound.Code))
		}
		return nil
	})
	if _, err := iErr.Read("MAIN.n"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("Read info error = %v, want ErrSymbolNotFound", err)
	}

	// The value read fails after a good info fetch.
	vErr := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(blob)}
		case ads.IGrpSymValByHnd:
			return headerErr(uint32(ads.ErrDeviceError.Code))
		}
		return nil
	})
	if _, err := vErr.Read("MAIN.n"); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("Read value error = %v, want ErrDeviceError", err)
	}

	// No cached info: Read fetches it first.
	unc := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(blob)}
		case ads.IGrpSymValByHnd:
			return &fakeResp{payload: readDataPayload([]byte{42, 0, 0, 0})}
		}
		return nil
	})
	v, err := unc.Read("MAIN.n")
	if err != nil {
		t.Fatalf("Read uncached: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read uncached = %#v, want int32(42)", v)
	}
}

func TestSymbolErrorPaths(t *testing.T) {
	// Short handle response and short payload.
	sh := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: readDataPayload([]byte{1, 2})}
		}
		return nil
	})
	if _, err := sh.CreateVariableHandle("MAIN.x"); err == nil {
		t.Error("CreateVariableHandle with a short response should fail")
	}
	pe := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: []byte{1, 2, 3, 4}}
		}
		return nil
	})
	if _, err := pe.CreateVariableHandle("MAIN.x"); err == nil {
		t.Error("CreateVariableHandle with a short payload should fail")
	}

	// DeleteVariableHandle: transport error and parse error.
	re := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			return headerErr(uint32(ads.ErrDeviceError.Code))
		}
		return nil
	})
	if err := re.DeleteVariableHandle(1); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("DeleteVariableHandle transport error = %v, want ErrDeviceError", err)
	}
	rp := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			return &fakeResp{payload: []byte{1, 2}}
		}
		return nil
	})
	if err := rp.DeleteVariableHandle(1); err == nil {
		t.Error("DeleteVariableHandle with a short payload should fail")
	}

	// Release drops the reverse cache entry.
	var lookups int32
	rl := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			atomic.AddInt32(&lookups, 1)
			return &fakeResp{payload: readDataPayload(u32LE(7))}
		case ads.CmdWrite:
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	if h, err := rl.CreateVariableHandle("MAIN.good"); err != nil || h != 7 {
		t.Fatalf("CreateVariableHandle = %d, %v; want 7", h, err)
	}
	if err := rl.DeleteVariableHandle(7); err != nil {
		t.Fatalf("DeleteVariableHandle: %v", err)
	}
	if h, err := rl.CreateVariableHandle("MAIN.good"); err != nil || h != 7 {
		t.Errorf("CreateVariableHandle after release = %d, %v; want 7", h, err)
	}
	if atomic.LoadInt32(&lookups) != 2 {
		t.Errorf("lookups = %d, want 2 (release dropped the cache)", lookups)
	}

	// ListSymbols: info request error and info parse error.
	li := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return headerErr(uint32(ads.ErrDeviceError.Code))
		}
		return nil
	})
	if _, err := li.ListSymbols(); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("ListSymbols info error = %v, want ErrDeviceError", err)
	}
	lp := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: []byte{1, 2, 3, 4}}
		}
		return nil
	})
	if _, err := lp.ListSymbols(); err == nil {
		t.Error("ListSymbols with a short info payload should fail")
	}

	// The blob fetch fails in several ways.
	uploadInfo := func(blobSize uint32) []byte {
		b := make([]byte, 8)
		binary.LittleEndian.PutUint32(b[0:4], 1) // count
		binary.LittleEndian.PutUint32(b[4:8], blobSize)
		return readDataPayload(b)
	}
	for _, tc := range []struct {
		name  string
		blob  func() *fakeResp
		check func(error) bool
	}{
		{"transport",
			func() *fakeResp { return headerErr(uint32(ads.ErrDeviceError.Code)) },
			func(err error) bool { return errors.Is(err, ads.ErrDeviceError) }},
		{"parse",
			func() *fakeResp { return &fakeResp{payload: []byte{1, 2, 3, 4}} },
			func(err error) bool { return err != nil }},
		{"result",
			func() *fakeResp { return &fakeResp{payload: readErrPayload(uint32(ads.ErrDeviceError.Code))} },
			func(err error) bool { return errors.Is(err, ads.ErrDeviceError) }},
		{"malformed",
			func() *fakeResp { return &fakeResp{payload: readDataPayload([]byte{1, 2})} },
			func(err error) bool { return err != nil }},
	} {
		c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
			if hdr.CmdId != ads.CmdRead {
				return nil
			}
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSymUploadInfo {
				return &fakeResp{payload: uploadInfo(2)}
			}
			return tc.blob()
		})
		if _, err := c.ListSymbols(); !tc.check(err) {
			t.Errorf("ListSymbols %s blob: err = %v", tc.name, err)
		}
	}

	// The info read fails in several ways.
	for _, tc := range []struct {
		name  string
		info  func() *fakeResp
		check func(error) bool
	}{
		{"transport",
			func() *fakeResp { return headerErr(uint32(ads.ErrDeviceError.Code)) },
			func(err error) bool { return errors.Is(err, ads.ErrDeviceError) }},
		{"parse",
			func() *fakeResp { return &fakeResp{payload: []byte{1, 2, 3, 4}} },
			func(err error) bool { return err != nil }},
		{"result",
			func() *fakeResp { return &fakeResp{payload: readErrPayload(uint32(ads.ErrDeviceError.Code))} },
			func(err error) bool { return errors.Is(err, ads.ErrDeviceError) }},
		{"malformed",
			func() *fakeResp { return &fakeResp{payload: readDataPayload([]byte{1, 2})} },
			func(err error) bool { return err != nil }},
	} {
		c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
			if hdr.CmdId != ads.CmdRead {
				return nil
			}
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return tc.info()
			}
			return nil
		})
		if _, err := c.SymbolInfo("MAIN.n"); !tc.check(err) {
			t.Errorf("SymbolInfo %s: err = %v", tc.name, err)
		}
	}
}

func TestWriteStatePortDeviceErrorPaths(t *testing.T) {
	// Write: transport not-found.
	w1 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			return headerErr(uint32(ads.ErrSymbolNotFound.Code))
		}
		return nil
	})
	if err := w1.WriteByHandle(1, []byte{0}); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("WriteByHandle transport error = %v, want ErrSymbolNotFound", err)
	}

	// Write: short response and result error.
	w2 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			return &fakeResp{payload: []byte{1, 2}}
		}
		return nil
	})
	if err := w2.WriteByHandle(1, []byte{0}); err == nil {
		t.Error("Write with a short response should fail")
	}
	w3 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			return &fakeResp{payload: writeErrPayload(uint32(ads.ErrSymbolNotFound.Code))}
		}
		return nil
	})
	if err := w3.WriteByHandle(1, []byte{0}); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("WriteByHandle result error = %v, want ErrSymbolNotFound", err)
	}

	// Write: the info fetch fails.
	wv := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return headerErr(uint32(ads.ErrSymbolNotFound.Code))
		}
		return nil
	})
	if err := wv.Write("MAIN.n", int32(1)); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("Write info error = %v, want ErrSymbolNotFound", err)
	}

	// SetState: transport error and parse error.
	s1 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWriteControl {
			return headerErr(uint32(ads.ErrDeviceError.Code))
		}
		return nil
	})
	if err := s1.SetState(State{AdsState: ads.StateRun}); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("SetState transport error = %v, want ErrDeviceError", err)
	}
	s2 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWriteControl {
			return &fakeResp{payload: []byte{1, 2}}
		}
		return nil
	})
	if err := s2.SetState(State{AdsState: ads.StateRun}); err == nil {
		t.Error("SetState with a short response should fail")
	}

	// ReadDeviceInfo: transport error.
	d1 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadDeviceInfo {
			return headerErr(uint32(ads.ErrDeviceError.Code))
		}
		return nil
	})
	if _, err := d1.ReadDeviceInfo(); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("ReadDeviceInfo transport error = %v, want ErrDeviceError", err)
	}
}

func TestRequestWriteFailure(t *testing.T) {
	// A dead connection fails the request.
	cconn, sconn := net.Pipe()
	_ = sconn.Close()
	c := newClient(cconn, time.Second)
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ReadByHandle(1, 4); err == nil {
		t.Fatal("request over a dead connection should fail")
	}
}

func TestReadLoopExitsOnCloseWhileBlocked(t *testing.T) {
	// Unsolicited frames fill the response channel.
	// Close must unblock the stuck readLoop.
	cconn, sconn := net.Pipe()
	c := newClient(cconn, time.Second)
	t.Cleanup(func() {
		_ = sconn.Close()
		_ = c.Close()
	})
	hdr := ads.Header{CmdId: ads.CmdRead, StateFlags: ads.StateFlagResponse, Length: 4}
	for i := 1; i <= 17; i++ {
		hdr.InvokeId = uint32(i)
		if _, err := sconn.Write(ads.EncodeFrame(hdr, []byte{0, 0, 0, 0})); err != nil {
			t.Fatalf("write frame %d: %v", i, err)
		}
	}
	time.Sleep(50 * time.Millisecond) // let readLoop block on the 17th send
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestSymbolInfoRaw(t *testing.T) {
	blob := symEntryBlob("MAIN.n", "DINT", 2, 4, ads.DTDInt)

	var infoHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, offset, size, tail := parseReadReq(t, payload)
		if group != ads.IGrpSymInfoByNameEx {
			t.Errorf("SymbolInfoRaw group = %#x, want 0xF009 (no handle lookup)", group)
			return nil
		}
		if offset != 0 || size != symbolInfoReadSize {
			t.Errorf("SymbolInfoRaw offset/size = %d/%d, want 0/%d", offset, size, symbolInfoReadSize)
		}
		if string(tail) != "MAIN.n" {
			t.Errorf("SymbolInfoRaw name tail = %q, want %q", tail, "MAIN.n")
		}
		atomic.AddInt32(&infoHits, 1)
		return &fakeResp{payload: readDataPayload(blob)}
	})

	got, err := c.SymbolInfoRaw("MAIN.n")
	if err != nil {
		t.Fatalf("SymbolInfoRaw: %v", err)
	}
	entries, err := ads.ParseSymbolEntries(got)
	if err != nil || len(entries) != 1 || entries[0].Name != "MAIN.n" {
		t.Fatalf("SymbolInfoRaw blob parses to %+v, err %v", entries, err)
	}

	// No caching: every call hits the wire.
	if _, err := c.SymbolInfoRaw("MAIN.n"); err != nil {
		t.Fatalf("SymbolInfoRaw second call: %v", err)
	}
	if atomic.LoadInt32(&infoHits) != 2 {
		t.Errorf("SymbolInfoRaw wire hits = %d, want 2", infoHits)
	}

	if _, err := c.SymbolInfoRaw(""); err == nil {
		t.Error(`SymbolInfoRaw("") should fail`)
	}
}
