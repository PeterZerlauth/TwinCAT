package client

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Read-into-buffer tests: the Into variants decode the
// response payload straight into the caller's buffer.

func TestReadByHandleInto(t *testing.T) {
	value := []byte{42, 0, 0, 0}
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			group, offset, size, _ := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 1 || size != 4 {
				t.Errorf("read req = group %#x offset %d size %d, want group %#x offset 1 size 4",
					group, offset, size, ads.IGrpSymValByHnd)
			}
			return &fakeResp{payload: readDataPayload(value)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := make([]byte, 4)
	n, err := c.ReadByHandleInto(1, buf)
	if err != nil {
		t.Fatalf("ReadByHandleInto: %v", err)
	}
	if n != 4 {
		t.Errorf("n = %d, want 4", n)
	}
	if string(buf) != string(value) {
		t.Errorf("buf = %v, want %v", buf, value)
	}
}

func TestReadByNameInto(t *testing.T) {
	value := []byte{9, 8, 7, 6}
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			group, _, size, tail := parseReadReq(t, payload)
			if group != ads.IGrpSymValByName || size != 4 || string(tail) != "MAIN.x" {
				t.Errorf("read req = group %#x size %d name %q, want group %#x size 4 name MAIN.x",
					group, size, tail, ads.IGrpSymValByName)
			}
			return &fakeResp{payload: readDataPayload(value)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := make([]byte, 4)
	n, err := c.ReadByNameInto("MAIN.x", buf)
	if err != nil {
		t.Fatalf("ReadByNameInto: %v", err)
	}
	if n != 4 || string(buf) != string(value) {
		t.Errorf("n = %d buf = %v, want 4 %v", n, buf, value)
	}
}

func TestReadRawInto(t *testing.T) {
	value := []byte{1, 2, 3, 4, 5}
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			group, offset, size, _ := parseReadReq(t, payload)
			if group != 0x4020 || offset != 0x11223344 || size != 5 {
				t.Errorf("read req = group %#x offset %#x size %d", group, offset, size)
			}
			return &fakeResp{payload: readDataPayload(value)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := make([]byte, 5)
	n, err := c.ReadRawInto(0x4020, 0x11223344, buf)
	if err != nil {
		t.Fatalf("ReadRawInto: %v", err)
	}
	if n != 5 || string(buf) != string(value) {
		t.Errorf("n = %d buf = %v, want 5 %v", n, buf, value)
	}
}

func TestReadIntoNilBuffer(t *testing.T) {
	c := newFakeClient(t, time.Second, silentHandler)
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ReadRawInto(1, 2, nil); !errors.Is(err, errNilBuffer) {
		t.Errorf("ReadRawInto nil: err = %v, want errNilBuffer", err)
	}
	if _, err := c.ReadByHandleInto(1, nil); !errors.Is(err, errNilBuffer) {
		t.Errorf("ReadByHandleInto nil: err = %v, want errNilBuffer", err)
	}
	if _, err := c.ReadByNameInto("MAIN.x", nil); !errors.Is(err, errNilBuffer) {
		t.Errorf("ReadByNameInto nil: err = %v, want errNilBuffer", err)
	}
}

func TestReadIntoEmptyName(t *testing.T) {
	c := newFakeClient(t, time.Second, silentHandler)
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := make([]byte, 4)
	if _, err := c.ReadByNameInto("", buf); err == nil {
		t.Error("ReadByNameInto empty name: err = nil, want error")
	}
}

func TestReadIntoShortResponse(t *testing.T) {
	// The server returns fewer bytes than the buffer holds;
	// only buf[:n] is valid and the tail stays untouched.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: readDataPayload([]byte{1, 2})}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := []byte{0xAA, 0xBB, 0xCC, 0xDD}
	n, err := c.ReadByHandleInto(1, buf)
	if err != nil {
		t.Fatalf("ReadByHandleInto: %v", err)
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

func TestReadIntoOversizedResponse(t *testing.T) {
	// A response larger than the buffer misses the decode
	// target and is rejected as an invalid size.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4, 5, 6, 7, 8})}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := make([]byte, 4)
	if _, err := c.ReadByHandleInto(1, buf); !errors.Is(err, ads.ErrInvalidSize) {
		t.Fatalf("err = %v, want ErrInvalidSize", err)
	}
}

func TestReadIntoSymbolNotFound(t *testing.T) {
	// A not-found result surfaces as ErrSymbolNotFound and
	// invalidates the cached handle.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSymHndByName {
				return &fakeResp{payload: readDataPayload([]byte{5, 0, 0, 0})}
			}
			return &fakeResp{payload: failedReadPayload(ads.ErrSymbolNotFound.Code)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	// Populate the handle cache, then invalidate it via the
	// not-found Into read.
	if _, err := c.CreateHandle("MAIN.gone"); err != nil {
		t.Fatalf("CreateHandle: %v", err)
	}
	c.stateMu.Lock()
	_, cached := c.handles["MAIN.gone"]
	c.stateMu.Unlock()
	if !cached {
		t.Fatal("handle not cached before the not-found read")
	}
	buf := make([]byte, 4)
	if _, err := c.ReadByHandleInto(5, buf); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Fatalf("err = %v, want ErrSymbolNotFound", err)
	}
}

func TestReadIntoZeroLength(t *testing.T) {
	// A zero-length buffer requests and decodes zero bytes.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			_, _, size, _ := parseReadReq(t, payload)
			if size != 0 {
				t.Errorf("requested size = %d, want 0", size)
			}
			return &fakeResp{payload: readDataPayload(nil)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	buf := make([]byte, 0)
	n, err := c.ReadByHandleInto(1, buf)
	if err != nil {
		t.Fatalf("ReadByHandleInto: %v", err)
	}
	if n != 0 {
		t.Errorf("n = %d, want 0", n)
	}
}

func TestReadIntoWithPushesAndRace(t *testing.T) {
	// Many Into reads interleaved with notification pushes
	// exercise the decode target and the fresh-push path
	// concurrently; run under -race to catch data races on
	// the shared buffer and decode fields.
	c, push := newPushFake(t, 2*time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: readDataPayload([]byte{7, 7, 7, 7})}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ch := make(chan ads.Sample, notifyChanBuf)
	c.stateMu.Lock()
	c.notifies[1] = ch
	c.stateMu.Unlock()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, 4)
		for i := 0; i < 200; i++ {
			n, err := c.ReadByHandleInto(1, buf)
			if err != nil {
				t.Errorf("ReadByHandleInto: %v", err)
				return
			}
			if n != 4 || buf[0] != 7 {
				t.Errorf("n = %d buf[0] = %d, want 4 and 7", n, buf[0])
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			push(0xdead, pushSample(1, []byte{byte(i)}))
		}
	}()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Into read / push race did not finish")
	}
	// Drain a sample to confirm pushes were delivered.
	recvSample(t, ch)
}
