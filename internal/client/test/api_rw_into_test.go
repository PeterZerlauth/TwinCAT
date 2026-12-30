package client_test

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// API-surface tests for the read/write-into-buffer methods.

func TestReadWriteIntoAPI(t *testing.T) {
	// By handle: the buffer length is the requested read size.
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		group, offset, readSize, writeSize, writeData := parseReadWriteReq(t, payload)
		if group != ads.IGrpSymValByHnd || offset != 5 || readSize != 4 ||
			writeSize != 4 || len(writeData) != 4 || writeData[0] != 9 {
			t.Errorf("read/write = group %#x offset %d read %d write %d data %v, "+
				"want 0xF005/5/4/4/{9,...}", group, offset, readSize, writeSize, writeData)
			return &fakeResp{payload: readErrPayload(ads.ErrDeviceError.Code)}
		}
		return &fakeResp{payload: readDataPayload([]byte{9, 9, 9, 9})}
	})
	buf := make([]byte, 4)
	if n, err := c.ReadWriteByHandleInto(5, []byte{9, 9, 9, 9}, buf); err != nil || n != 4 ||
		buf[0] != 9 || buf[3] != 9 {
		t.Errorf("ReadWriteByHandleInto = %d, %v, buf %v", n, err, buf)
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
	hbuf := make([]byte, 4)
	if n, err := raw.ReadWriteInto(ads.IGrpSymHndByName, 0, []byte("MAIN.x"), hbuf); err != nil || n != 4 {
		t.Fatalf("ReadWriteInto 0xF003 = %d, %v", n, err)
	}
	if hbuf[0] != 7 || hbuf[1] != 0 || hbuf[2] != 0 || hbuf[3] != 0 {
		t.Errorf("handle read back = %v, want 7", hbuf)
	}
}

func TestReadWriteIntoInvalidatesHandle(t *testing.T) {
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
			group, _, _, _, _ := parseReadWriteReq(t, payload)
			if group == ads.IGrpSymValByHnd {
				return &fakeResp{payload: readErrPayload(ads.ErrSymbolNotFound.Code)}
			}
		}
		return nil
	})
	if h, err := c.CreateHandle("MAIN.x"); err != nil || h != 5 {
		t.Fatalf("CreateHandle = %d, %v", h, err)
	}
	buf := make([]byte, 4)
	if _, err := c.ReadWriteByHandleInto(5, []byte{1}, buf); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Fatalf("ReadWriteByHandleInto unknown = %v, want ErrSymbolNotFound", err)
	}
	if h, err := c.CreateHandle("MAIN.x"); err != nil || h != 5 {
		t.Fatalf("CreateHandle after invalidation = %d, %v", h, err)
	}
	if atomic.LoadInt32(&handleHits) != 2 {
		t.Errorf("handle lookups = %d, want 2 (cache must have been invalidated)", handleHits)
	}
}
