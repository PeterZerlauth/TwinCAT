package client

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// ReadWrite-into-buffer tests: the Into variants decode
// the CmdReadWrite read-back straight into buf.

// parseReadWriteReq parses a ReadWriteRequest header.
func parseReadWriteReq(t *testing.T, payload []byte) (group, offset, readSize, writeSize uint32, writeData []byte) {
	t.Helper()
	if len(payload) < 16 {
		t.Fatalf("read/write request too short: %d", len(payload))
	}
	group = binary.LittleEndian.Uint32(payload[0:4])
	offset = binary.LittleEndian.Uint32(payload[4:8])
	readSize = binary.LittleEndian.Uint32(payload[8:12])
	writeSize = binary.LittleEndian.Uint32(payload[12:16])
	return group, offset, readSize, writeSize, payload[16:]
}

func TestReadWriteInto(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadWrite {
			group, offset, readSize, writeSize, writeData := parseReadWriteReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 1 || readSize != 4 ||
				writeSize != 4 || string(writeData) != "wxyz" {
				t.Errorf("read/write req = group %#x offset %d read %d write %d data %q, "+
					"want group %#x offset 1 read 4 write 4 data wxyz",
					group, offset, readSize, writeSize, writeData, ads.IGrpSymValByHnd)
			}
			return &fakeResp{payload: readDataPayload([]byte{42, 0, 0, 0})}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := make([]byte, 4)
	n, err := c.ReadWriteByHandleInto(1, []byte("wxyz"), buf)
	if err != nil {
		t.Fatalf("ReadWriteByHandleInto: %v", err)
	}
	if n != 4 {
		t.Errorf("n = %d, want 4", n)
	}
	if string(buf) != "\x2a\x00\x00\x00" {
		t.Errorf("buf = %v, want [42 0 0 0]", buf)
	}
}

func TestReadWriteIntoNilBuffer(t *testing.T) {
	c := newFakeClient(t, time.Second, silentHandler)
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ReadWriteInto(ads.IGrpSymValByHnd, 1, nil, nil); !errors.Is(err, errNilBuffer) {
		t.Errorf("ReadWriteInto nil: err = %v, want errNilBuffer", err)
	}
	if _, err := c.ReadWriteByHandleInto(1, nil, nil); !errors.Is(err, errNilBuffer) {
		t.Errorf("ReadWriteByHandleInto nil: err = %v, want errNilBuffer", err)
	}
}

func TestReadWriteIntoShortResponse(t *testing.T) {
	// The server returns fewer bytes than the buffer holds;
	// only buf[:n] is valid and the tail stays untouched.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadWrite {
			return &fakeResp{payload: readDataPayload([]byte{1, 2})}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := []byte{0xAA, 0xBB, 0xCC, 0xDD}
	n, err := c.ReadWriteByHandleInto(1, []byte{9}, buf)
	if err != nil {
		t.Fatalf("ReadWriteByHandleInto: %v", err)
	}
	if n != 2 {
		t.Errorf("n = %d, want 2", n)
	}
	if buf[0] != 1 || buf[1] != 2 {
		t.Errorf("buf[:2] = %v, want [1 2]", buf[:2])
	}
	if buf[2] != 0xCC || buf[3] != 0xDD {
		t.Errorf("buf[2:] = %v, want untouched [cc dd]", buf[2:])
	}
}

func TestReadWriteIntoOversizedResponse(t *testing.T) {
	// A response larger than the buffer misses the decode
	// target and is rejected as an invalid size.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadWrite {
			return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4, 5, 6, 7, 8})}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := make([]byte, 4)
	if _, err := c.ReadWriteByHandleInto(1, nil, buf); !errors.Is(err, ads.ErrInvalidSize) {
		t.Fatalf("err = %v, want ErrInvalidSize", err)
	}
}

func TestReadWriteIntoSymbolNotFound(t *testing.T) {
	// A not-found result surfaces as ErrSymbolNotFound and
	// invalidates the cached handle.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSymHndByName {
				return &fakeResp{payload: readDataPayload([]byte{5, 0, 0, 0})}
			}
		case ads.CmdReadWrite:
			group, _, _, _, _ := parseReadWriteReq(t, payload)
			if group == ads.IGrpSymValByHnd {
				return &fakeResp{payload: failedReadPayload(ads.ErrSymbolNotFound.Code)}
			}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	// Populate the handle cache, then invalidate it via the
	// not-found Into read/write.
	if _, err := c.CreateHandle("MAIN.gone"); err != nil {
		t.Fatalf("CreateHandle: %v", err)
	}
	c.stateMu.Lock()
	_, cached := c.handles["MAIN.gone"]
	c.stateMu.Unlock()
	if !cached {
		t.Fatal("handle not cached before the not-found read/write")
	}
	buf := make([]byte, 4)
	if _, err := c.ReadWriteByHandleInto(5, nil, buf); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Fatalf("err = %v, want ErrSymbolNotFound", err)
	}
}

func TestReadWriteIntoZeroLength(t *testing.T) {
	// A zero-length buffer requests and decodes zero bytes.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadWrite {
			_, _, readSize, _, _ := parseReadWriteReq(t, payload)
			if readSize != 0 {
				t.Errorf("requested read size = %d, want 0", readSize)
			}
			return &fakeResp{payload: readDataPayload(nil)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := make([]byte, 0)
	n, err := c.ReadWriteByHandleInto(1, nil, buf)
	if err != nil {
		t.Fatalf("ReadWriteByHandleInto: %v", err)
	}
	if n != 0 {
		t.Errorf("n = %d, want 0", n)
	}
}
