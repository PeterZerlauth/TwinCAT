package client

import (
	"encoding/binary"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// --- raw writes

func TestWriteAPI(t *testing.T) {
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSymHndByName {
				return &fakeResp{payload: readDataPayload(u32LE(5))}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 5 || len(data) != 1 || data[0] != 1 {
				t.Errorf("write = group %#x offset %d data %v, want 0xF005/5/{1}", group, offset, data)
				return &fakeResp{payload: writeErrPayload(uint32(ads.ErrDeviceError.Code))}
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	// Raw, by handle, and by name (via 0xF003).
	if err := c.WriteRaw(ads.IGrpSymValByHnd, 5, []byte{1}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := c.WriteByHandle(5, []byte{1}); err != nil {
		t.Fatalf("WriteByHandle: %v", err)
	}
	if err := c.WriteByName("MAIN.n", []byte{1}); err != nil {
		t.Fatalf("WriteByName: %v", err)
	}

	// A write error result propagates.
	denied := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			return &fakeResp{payload: writeErrPayload(uint32(ads.ErrAccessDenied.Code))}
		}
		return nil
	})
	if err := denied.WriteRaw(ads.IGrpSymValByHnd, 1, []byte{0}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("Write denied = %v, want ErrAccessDenied", err)
	}

	// An unknown name fails at the handle step.
	var writes int32
	unknown := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readErrPayload(uint32(ads.ErrSymbolNotFound.Code))}
		case ads.CmdWrite:
			atomic.AddInt32(&writes, 1)
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	if err := unknown.WriteByName("MAIN.nope", []byte{1}); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("WriteByName unknown = %v, want ErrSymbolNotFound", err)
	}
	if atomic.LoadInt32(&writes) != 0 {
		t.Error("WriteByName wrote to the wire despite the failed lookup")
	}
}

// --- atomic read/write

func TestReadWriteAPI(t *testing.T) {
	// One CmdReadWrite carries header plus write data.
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		group, offset, readSize, writeSize, writeData := parseReadWriteReq(t, payload)
		if group != ads.IGrpSymValByHnd || offset != 5 || readSize != 4 ||
			writeSize != 4 || len(writeData) != 4 ||
			writeData[0] != 9 || writeData[3] != 9 {
			t.Errorf("read/write = group %#x offset %d read %d write %d data %v, "+
				"want 0xF005/5/4/4/{9,9,9,9}", group, offset, readSize, writeSize, writeData)
			return &fakeResp{payload: readErrPayload(uint32(ads.ErrDeviceError.Code))}
		}
		return &fakeResp{payload: readDataPayload([]byte{9, 9, 9, 9})}
	})
	got, err := c.ReadWriteByHandle(5, 4, []byte{9, 9, 9, 9})
	if err != nil {
		t.Fatalf("ReadWriteByHandle: %v", err)
	}
	if len(got) != 4 || got[0] != 9 || got[3] != 9 {
		t.Errorf("read back = %v, want {9,9,9,9}", got)
	}

	// Raw form: name as write data, handle as read.
	raw := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		group, _, readSize, writeSize, writeData := parseReadWriteReq(t, payload)
		if group != ads.IGrpSymHndByName || readSize != 4 ||
			writeSize != uint32(len("MAIN.x")) || string(writeData) != "MAIN.x" {
			t.Errorf("raw read/write = group %#x read %d write %q", group, readSize, writeData)
		}
		return &fakeResp{payload: readDataPayload(u32LE(7))}
	})
	hb, err := raw.ReadWrite(ads.IGrpSymHndByName, 0, 4, []byte("MAIN.x"))
	if err != nil {
		t.Fatalf("ReadWrite 0xF003: %v", err)
	}
	if len(hb) != 4 || binary.LittleEndian.Uint32(hb) != 7 {
		t.Errorf("handle read back = %v, want 7", hb)
	}

	// Error results propagate.
	denied := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadWrite {
			return &fakeResp{payload: readErrPayload(uint32(ads.ErrAccessDenied.Code))}
		}
		return nil
	})
	if _, err := denied.ReadWriteByHandle(1, 4, []byte{0}); !errors.Is(err, ads.ErrAccessDenied) {
		t.Errorf("read/write denied = %v, want ErrAccessDenied", err)
	}

	// An overlong response is a protocol violation.
	over := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadWrite {
			return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4, 5})}
		}
		return nil
	})
	if _, err := over.ReadWriteByHandle(1, 4, []byte{0}); !errors.Is(err, ads.ErrInvalidSize) {
		t.Errorf("overlong read = %v, want ErrInvalidSize", err)
	}

	// A short payload fails to parse.
	short := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadWrite {
			return &fakeResp{payload: []byte{0x01, 0x02}}
		}
		return nil
	})
	if _, err := short.ReadWriteByHandle(1, 4, nil); err == nil {
		t.Error("short read/write response should fail")
	}
}

func TestReadWriteInvalidatesHandle(t *testing.T) {
	// A not-found invalidates the cached handle.
	var handleHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSymHndByName {
				atomic.AddInt32(&handleHits, 1)
				return &fakeResp{payload: readDataPayload(u32LE(5))}
			}
		case ads.CmdReadWrite:
			// Only 0xF005 is scripted here.
			group, _, _, _, _ := parseReadWriteReq(t, payload)
			if group == ads.IGrpSymValByHnd {
				return &fakeResp{payload: readErrPayload(uint32(ads.ErrSymbolNotFound.Code))}
			}
		}
		return nil
	})
	if h, err := c.CreateVariableHandle("MAIN.x"); err != nil || h != 5 {
		t.Fatalf("CreateVariableHandle = %d, %v", h, err)
	}
	if _, err := c.ReadWriteByHandle(5, 4, []byte{1}); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Fatalf("ReadWriteByHandle unknown = %v, want ErrSymbolNotFound", err)
	}
	if h, err := c.CreateVariableHandle("MAIN.x"); err != nil || h != 5 {
		t.Fatalf("CreateVariableHandle after invalidation = %d, %v", h, err)
	}
	if atomic.LoadInt32(&handleHits) != 2 {
		t.Errorf("handle lookups = %d, want 2 (cache must have been invalidated)", handleHits)
	}
}
