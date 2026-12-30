package client

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Device-notification tests on the fake router.

// newPushFake is a fake router with a push writer.
// It emits CmdDevNote frames like the real router.
func newPushFake(t *testing.T, timeout time.Duration, handle func(ads.Header, []byte) *fakeResp) (*Client, func(invokeId uint32, payload []byte)) {
	t.Helper()
	cconn, sconn := net.Pipe()
	routNetId := mustTestNetId(t)

	// The readLoop starts after the PortConnect handshake.
	c := NewClient()
	c.timeout = timeout
	c.conn = cconn
	go func() {
		if _, err := io.ReadFull(sconn, make([]byte, ads.PortConnectRequestSize)); err != nil {
			return
		}
		if _, err := sconn.Write(ads.EncodePortConnectResponse(routNetId, testPort)); err != nil {
			return
		}
		for {
			hdr, payload, err := ads.DecodeFrame(sconn)
			if err != nil {
				return
			}
			resp := handle(hdr, payload)
			if resp == nil && hdr.CmdId == ads.CmdReadWrite {
				// CreateHandle resolves via ReadWrite 0xF003; retry
				// handlers that script the CmdRead lookup shape.
				if h2, p2, ok := handleLookupReq(hdr, payload); ok {
					resp = handle(h2, p2)
				}
			}
			if resp == nil {
				continue
			}
			if resp.delay > 0 {
				time.Sleep(resp.delay)
			}
			respHdr := ads.Header{
				TargetNetId: hdr.SourceNetId,
				TargetPort:  hdr.SourcePort,
				SourceNetId: routNetId,
				SourcePort:  hdr.TargetPort,
				CmdId:       hdr.CmdId,
				StateFlags:  ads.StateFlagResponse,
				Length:      uint32(len(resp.payload)),
				ErrorCode:   resp.code,
				InvokeId:    hdr.InvokeId,
			}
			if resp.stateRequest {
				respHdr.StateFlags = ads.StateFlagRequest
			}
			if resp.invokeId != nil {
				respHdr.InvokeId = *resp.invokeId
			}
			if _, err := sconn.Write(ads.EncodeFrame(respHdr, resp.payload)); err != nil {
				return
			}
		}
	}()
	if err := c.portConnect(); err != nil {
		t.Fatalf("portConnect: %v", err)
	}
	go c.readLoop(cconn)
	t.Cleanup(func() {
		_ = sconn.Close()
		_ = c.Close()
	})
	push := func(invokeId uint32, payload []byte) {
		hdr := ads.Header{
			TargetNetId: routNetId,
			TargetPort:  testPort,
			SourceNetId: routNetId,
			SourcePort:  851,
			CmdId:       ads.CmdDevNote,
			StateFlags:  ads.StateFlagRequest,
			Length:      uint32(len(payload)),
			InvokeId:    invokeId,
		}
		_, _ = sconn.Write(ads.EncodeFrame(hdr, payload))
	}
	return c, push
}

// symInfoBlob hand-builds one symbol entry blob.
func symInfoBlob(name string, handle, size, dataType uint32) []byte {
	const typ = "DINT"
	var b []byte
	u32 := func(v uint32) {
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], v)
		b = append(b, buf[:]...)
	}
	u16 := func(v uint16) {
		var buf [2]byte
		binary.LittleEndian.PutUint16(buf[:], v)
		b = append(b, buf[:]...)
	}
	u32(uint32(30 + len(name) + 1 + len(typ) + 1 + 1)) // entryLength
	u32(ads.IGrpSymValByHnd)
	u32(handle) // IOffset: the symbol handle
	u32(size)
	u32(dataType)
	u32(0) // flags
	u16(uint16(len(name)))
	u16(uint16(len(typ)))
	u16(0) // comment length
	b = append(b, name...)
	b = append(b, 0)
	b = append(b, typ...)
	b = append(b, 0)
	b = append(b, 0) // empty NUL-terminated comment
	return b
}

// addDevNoteResp builds an ADD response payload.
// 8 bytes: {Result, hNotify}.
func addDevNoteResp(result, hNotify uint32) []byte {
	p := make([]byte, 8)
	binary.LittleEndian.PutUint32(p[0:4], result)
	binary.LittleEndian.PutUint32(p[4:8], hNotify)
	return p
}

// resultPayload builds a 4-byte {Result} response.
func resultPayload(result uint32) []byte {
	p := make([]byte, 4)
	binary.LittleEndian.PutUint32(p[0:4], result)
	return p
}

// failedReadPayload builds a CmdRead failure payload.
func failedReadPayload(result uint32) []byte {
	p := make([]byte, 8)
	binary.LittleEndian.PutUint32(p[0:4], result)
	return p
}

// toFiletime converts a time to wire FILETIME.
func toFiletime(ts time.Time) uint64 {
	return uint64(ts.UnixNano()/100) + ads.FiletimeEpoch
}

// pushSample builds a single-sample push payload.
func pushSample(handle uint32, value []byte) []byte {
	return ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: toFiletime(time.Date(2026, 12, 22, 10, 30, 0, 0, time.UTC)),
		Samples:   []ads.DevNoteSample{{Handle: handle, Data: value}},
	}})
}

// notifyHandler scripts a healthy ADD round-trip.
// It checks every ADD payload against want.
func notifyHandler(t *testing.T, name string, want ads.AddDevNoteRequest, addResp []byte) func(hdr ads.Header, payload []byte) *fakeResp {
	t.Helper()
	return func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, tail := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				// 0xF003 lookups carry the name NUL-terminated.
				if string(tail) != name+"\x00" {
					t.Errorf("CreateHandle name = %q, want %q", tail, name+"\x00")
				}
				return &fakeResp{payload: readDataPayload([]byte{1, 0, 0, 0})}
			case ads.IGrpSymInfoByNameEx:
				if string(tail) != name+"\x00" {
					t.Errorf("ReadSymbol name = %q, want %q", tail, name+"\x00")
				}
				return &fakeResp{payload: readDataPayload(symInfoBlob(name, 1, 4, symbol.DINT))}
			}
		case ads.CmdAddDevNote:
			if len(payload) != 40 {
				t.Errorf("ADD payload = %d bytes, want 40", len(payload))
				return &fakeResp{payload: resultPayload(ads.ErrDeviceInvalidParam.Code)}
			}
			got := ads.AddDevNoteRequest{
				IGroup:    binary.LittleEndian.Uint32(payload[0:4]),
				IOffset:   binary.LittleEndian.Uint32(payload[4:8]),
				CbSample:  binary.LittleEndian.Uint32(payload[8:12]),
				TransMode: binary.LittleEndian.Uint32(payload[12:16]),
				MaxDelay:  binary.LittleEndian.Uint32(payload[16:20]),
				CycleTime: binary.LittleEndian.Uint32(payload[20:24]),
			}
			if got != want {
				t.Errorf("ADD request = %+v, want %+v", got, want)
			}
			return &fakeResp{payload: addResp}
		}
		return nil
	}
}

// recvSample gets one sample or fails the test.
func recvSample(t *testing.T, ch <-chan ads.Sample) ads.Sample {
	t.Helper()
	select {
	case s := <-ch:
		return s
	case <-time.After(2 * time.Second):
		t.Fatal("no notification sample received")
		return ads.Sample{}
	}
}

func TestNotificationsCycleDelivery(t *testing.T) {
	want := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   1,
		CbSample:  4,
		TransMode: uint32(ads.TransServerCycle),
		CycleTime: 100000, // 10ms in 100ns wire units
	}
	c, push := newPushFake(t, time.Second, notifyHandler(t, "MAIN.nCounter", want, addDevNoteResp(0, 77)))
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	h, ch, err := c.AddNotification("MAIN.nCounter", ads.TransServerCycle, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("AddNotification: %v", err)
	}
	if h != 77 {
		t.Fatalf("handle = %d, want 77", h)
	}

	// The registered handle's sample arrives.
	value := []byte{42, 0, 0, 0}
	push(0xdead, pushSample(77, value))
	s := recvSample(t, ch)
	if s.Handle != 77 {
		t.Errorf("sample handle = %d, want 77", s.Handle)
	}
	if string(s.Value) != string(value) {
		t.Errorf("sample value = %v, want %v", s.Value, value)
	}
	wantTS := time.Date(2026, 12, 22, 10, 30, 0, 0, time.UTC)
	if !s.Timestamp.Equal(wantTS) {
		t.Errorf("sample timestamp = %v, want %v", s.Timestamp, wantTS)
	}

	// A malformed push is dropped; the reader stays.
	push(0xdead, []byte{1, 2, 3})
	push(0xdead, pushSample(77, []byte{43, 0, 0, 0}))
	s = recvSample(t, ch)
	if string(s.Value) != "\x2b\x00\x00\x00" {
		t.Errorf("sample value after malformed push = %v, want 43", s.Value)
	}

	// An unknown-handle sample is dropped.
	push(0xdead, pushSample(999, []byte{9, 9, 9, 9}))
	push(0xdead, pushSample(77, []byte{44, 0, 0, 0}))
	s = recvSample(t, ch)
	if string(s.Value) != "\x2c\x00\x00\x00" {
		t.Errorf("sample value after unknown-handle push = %v, want 44", s.Value)
	}
}

func TestNotificationsOnCha(t *testing.T) {
	// ONCHA sends CycleTime = 0, unused by the server.
	want := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   1,
		CbSample:  4,
		TransMode: uint32(ads.TransServerOnCha),
	}
	c, push := newPushFake(t, time.Second, notifyHandler(t, "MAIN.byFlag", want, addDevNoteResp(0, 78)))
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	h, ch, err := c.AddNotification("MAIN.byFlag", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("AddNotification: %v", err)
	}
	push(0xdead, pushSample(h, []byte{1}))
	s := recvSample(t, ch)
	if string(s.Value) != "\x01" {
		t.Errorf("sample value = %v, want 1", s.Value)
	}

	// A negative cycle time fails before the wire.
	if _, _, err := c.AddNotification("MAIN.byFlag", ads.TransServerOnCha, -time.Second); err == nil {
		t.Fatal("negative cycle time: err = nil, want error")
	}
}

func TestNotificationsErrors(t *testing.T) {
	t.Run("UnknownSymbol", func(t *testing.T) {
		var addSeen bool
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			switch hdr.CmdId {
			case ads.CmdRead:
				group, _, _, _ := parseReadReq(t, payload)
				if group == ads.IGrpSymHndByName {
					return &fakeResp{payload: failedReadPayload(ads.ErrSymbolNotFound.Code)}
				}
			case ads.CmdAddDevNote:
				addSeen = true
			}
			return nil
		})
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		_, _, err := c.AddNotification("MAIN.nope", ads.TransServerCycle, time.Millisecond)
		if !errors.Is(err, ads.ErrSymbolNotFound) {
			t.Fatalf("AddNotification: err = %v, want ErrSymbolNotFound", err)
		}
		if addSeen {
			t.Error("ADD sent despite unknown symbol")
		}
	})

	t.Run("AddPayloadError", func(t *testing.T) {
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			switch hdr.CmdId {
			case ads.CmdRead:
				group, _, _, _ := parseReadReq(t, payload)
				switch group {
				case ads.IGrpSymHndByName:
					return &fakeResp{payload: readDataPayload([]byte{1, 0, 0, 0})}
				case ads.IGrpSymInfoByNameEx:
					return &fakeResp{payload: readDataPayload(symInfoBlob("MAIN.nCounter", 1, 4, symbol.DINT))}
				}
			case ads.CmdAddDevNote:
				return &fakeResp{payload: addDevNoteResp(ads.ErrInvalidWatchSize.Code, 0)}
			}
			return nil
		})
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		_, _, err := c.AddNotification("MAIN.nCounter", ads.TransServerCycle, time.Millisecond)
		if !errors.Is(err, ads.ErrInvalidWatchSize) {
			t.Fatalf("AddNotification: err = %v, want ErrInvalidWatchSize", err)
		}
	})

	t.Run("AddHeaderError", func(t *testing.T) {
		// The router rejects ADD at the header level.
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			switch hdr.CmdId {
			case ads.CmdRead:
				group, _, _, _ := parseReadReq(t, payload)
				switch group {
				case ads.IGrpSymHndByName:
					return &fakeResp{payload: readDataPayload([]byte{1, 0, 0, 0})}
				case ads.IGrpSymInfoByNameEx:
					return &fakeResp{payload: readDataPayload(symInfoBlob("MAIN.nCounter", 1, 4, symbol.DINT))}
				}
			case ads.CmdAddDevNote:
				return &fakeResp{code: ads.ErrPortNotRegistered.Code, payload: addDevNoteResp(0, 77)}
			}
			return nil
		})
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		_, _, err := c.AddNotification("MAIN.nCounter", ads.TransServerCycle, time.Millisecond)
		if !errors.Is(err, ads.ErrPortNotRegistered) {
			t.Fatalf("AddNotification: err = %v, want ErrPortNotRegistered", err)
		}
	})

	t.Run("AddResponseWithoutHandle", func(t *testing.T) {
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			switch hdr.CmdId {
			case ads.CmdRead:
				group, _, _, _ := parseReadReq(t, payload)
				switch group {
				case ads.IGrpSymHndByName:
					return &fakeResp{payload: readDataPayload([]byte{1, 0, 0, 0})}
				case ads.IGrpSymInfoByNameEx:
					return &fakeResp{payload: readDataPayload(symInfoBlob("MAIN.nCounter", 1, 4, symbol.DINT))}
				}
			case ads.CmdAddDevNote:
				return &fakeResp{payload: resultPayload(0)} // success shape without hNotify
			}
			return nil
		})
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		_, _, err := c.AddNotification("MAIN.nCounter", ads.TransServerCycle, time.Millisecond)
		if err == nil {
			t.Fatal("AddNotification: err = nil, want error for handleless ADD response")
		}
	})
}

func TestDeleteNotification(t *testing.T) {
	want := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   1,
		CbSample:  4,
		TransMode: uint32(ads.TransServerCycle),
		CycleTime: 100000,
	}
	notify := notifyHandler(t, "MAIN.nCounter", want, addDevNoteResp(0, 77))
	var delPayload []byte
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdDelDevNote {
			delPayload = append([]byte(nil), payload...)
			return &fakeResp{payload: resultPayload(0)}
		}
		return notify(hdr, payload)
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	h, ch, err := c.AddNotification("MAIN.nCounter", ads.TransServerCycle, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("AddNotification: %v", err)
	}
	if err := c.DeleteNotification(h); err != nil {
		t.Fatalf("DeleteNotification: %v", err)
	}
	if string(delPayload) != string(ads.DelDevNoteRequest{Handle: 77}.Encode()) {
		t.Errorf("DEL payload = %v, want handle 77", delPayload)
	}

	// The channel is closed and the registry entry gone.
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("channel still open after DeleteNotification")
		}
	case <-time.After(time.Second):
		t.Fatal("channel not closed after DeleteNotification")
	}
	c.stateMu.Lock()
	n := len(c.notifies)
	c.stateMu.Unlock()
	if n != 0 {
		t.Errorf("registry holds %d entries after DeleteNotification, want 0", n)
	}

	// An unknown handle fails and closes its channel.
	c2 := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdDelDevNote:
			return &fakeResp{payload: resultPayload(ads.ErrNotifyHandleInvalid.Code)}
		}
		return nil
	})
	if err := c2.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ch2 := make(chan ads.Sample, notifyChanBuf)
	c2.stateMu.Lock()
	c2.notifies[999] = ch2
	c2.stateMu.Unlock()
	if err := c2.DeleteNotification(999); !errors.Is(err, ads.ErrNotifyHandleInvalid) {
		t.Fatalf("DeleteNotification unknown handle: err = %v, want ErrNotifyHandleInvalid", err)
	}
	select {
	case _, ok := <-ch2:
		if ok {
			t.Error("channel still open after unknown-handle DEL")
		}
	case <-time.After(time.Second):
		t.Fatal("channel not closed after unknown-handle DEL")
	}

	// After Close, DEL fails with ads.ErrClosed.
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.DeleteNotification(77); !errors.Is(err, ads.ErrClosed) {
		t.Fatalf("DeleteNotification after Close: err = %v, want ads.ErrClosed", err)
	}
}

func TestNotificationsClose(t *testing.T) {
	want := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   1,
		CbSample:  4,
		TransMode: uint32(ads.TransServerOnCha),
	}
	c := newFakeClient(t, time.Second, notifyHandler(t, "MAIN.nCounter", want, addDevNoteResp(0, 77)))
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, ch, err := c.AddNotification("MAIN.nCounter", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("AddNotification: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Close closes every live channel.
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("channel still open after Close")
		}
	case <-time.After(time.Second):
		t.Fatal("channel not closed after Close")
	}
	// Double Close is safe.
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestDeliverSampleOverflow(t *testing.T) {
	// Overflowing drops the oldest undelivered samples.
	// Newest notifyChanBuf samples remain, in order.
	c := newFakeClient(t, time.Second, func(ads.Header, []byte) *fakeResp { return nil })
	ch := make(chan ads.Sample, notifyChanBuf)
	c.stateMu.Lock()
	c.notifies[1] = ch
	c.stateMu.Unlock()

	const total = notifyChanBuf + 10
	for i := 1; i <= total; i++ {
		c.deliverSample(ads.Sample{Handle: 1, Value: []byte{byte(i)}})
	}
	for i := 0; i < notifyChanBuf; i++ {
		want := byte(total - notifyChanBuf + 1 + i)
		select {
		case s := <-ch:
			if s.Value[0] != want {
				t.Fatalf("drained sample %d = %d, want %d", i, s.Value[0], want)
			}
		default:
			t.Fatalf("channel empty at drain step %d", i)
		}
	}
	select {
	case s := <-ch:
		t.Fatalf("channel not empty after draining %d samples, got %+v", notifyChanBuf, s)
	default:
	}

	// Unknown-handle samples are dropped, not fatal.
	c.deliverSample(ads.Sample{Handle: 2, Value: []byte{1}})
}

func TestPushDoesNotDisturbRequest(t *testing.T) {
	// A colliding push must not reach the request waiter.
	// The readLoop classifies 0x08 by cmdId first.
	invokeCh := make(chan uint32, 1)
	c, push := newPushFake(t, 2*time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			invokeCh <- hdr.InvokeId
			time.Sleep(50 * time.Millisecond)
			return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4})}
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

	type readResult struct {
		data []byte
		err  error
	}
	resultCh := make(chan readResult, 1)
	go func() {
		data, err := c.ReadByHandle(1, 4)
		resultCh <- readResult{data, err}
	}()

	// Emit the colliding push mid-request.
	invokeId := <-invokeCh
	push(invokeId, pushSample(1, []byte{7, 7, 7, 7}))

	select {
	case r := <-resultCh:
		if r.err != nil {
			t.Fatalf("ReadByHandle with colliding push: err = %v", r.err)
		}
		if string(r.data) != "\x01\x02\x03\x04" {
			t.Errorf("data = %v, want 1,2,3,4", r.data)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ReadByHandle did not complete with a colliding push in flight")
	}

	// The push still reached its notification channel.
	s := recvSample(t, ch)
	if string(s.Value) != "\x07\x07\x07\x07" {
		t.Errorf("sample value = %v, want 7s", s.Value)
	}
}
