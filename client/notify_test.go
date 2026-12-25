package client

import (
	"encoding/binary"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// The tests below drive the device-notification API (notify.go) against the
// scripted fake router of client_test.go, extended by newPushFake: the fake
// can also emit server→client CmdDevNote push frames, so tests exercise the
// readLoop's cmdId-first classification and the hNotify demultiplexing.

// newPushFake is newFakeClient's engine plus a push writer: it returns the
// Client and a func that writes one CmdDevNote push frame in the shape the
// real router's deliverPush produces (router NetId as source, the client's
// claimed port as target, StateFlagRequest). The push writer runs on the
// caller's goroutine while responses are written from the fake's reader
// goroutine; net.Pipe serializes concurrent writes, and frames arrive (and
// are processed) in write order.
func newPushFake(t *testing.T, timeout time.Duration, handle func(ads.Header, []byte) *fakeResp) (*Client, func(invokeId uint32, payload []byte)) {
	t.Helper()
	cconn, sconn := net.Pipe()
	routNetId := mustTestNetId(t)

	c := newClient(cconn, timeout)
	go func() {
		for {
			hdr, payload, err := ads.DecodeFrame(sconn)
			if err != nil {
				return
			}
			resp := handle(hdr, payload)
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

// symInfoBlob hand-builds one symbol entry blob (30-byte header plus
// NUL-terminated name, type and comment), the format the server's symbol
// upload serves and ads.ParseSymbolEntries walks.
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

// addDevNoteResp builds the ADD response payload: 8 bytes
// {Result, hNotify} on success (server/notification.go wire contract).
func addDevNoteResp(result, hNotify uint32) []byte {
	p := make([]byte, 8)
	binary.LittleEndian.PutUint32(p[0:4], result)
	binary.LittleEndian.PutUint32(p[4:8], hNotify)
	return p
}

// resultPayload builds the 4-byte {Result} response shape (DEL, and ADD
// failures).
func resultPayload(result uint32) []byte {
	p := make([]byte, 4)
	binary.LittleEndian.PutUint32(p[0:4], result)
	return p
}

// failedReadPayload builds a CmdRead failure payload: {result, length=0}
// with no data (ParseReadResponse accepts it, Result carries the error).
func failedReadPayload(result uint32) []byte {
	p := make([]byte, 8)
	binary.LittleEndian.PutUint32(p[0:4], result)
	return p
}

// toFiletime converts a time to the wire's FILETIME (100ns ticks since
// 1601-01-01).
func toFiletime(ts time.Time) uint64 {
	return uint64(ts.UnixNano()/100) + ads.FiletimeEpoch
}

// pushSample builds a one-stamp, one-sample push payload for the given
// notification handle and value.
func pushSample(handle uint32, value []byte) []byte {
	return ads.EncodeDevNotePush([]ads.DevNoteStamp{{
		Timestamp: toFiletime(time.Date(2026, 12, 22, 10, 30, 0, 0, time.UTC)),
		Samples:   []ads.DevNoteSample{{Handle: handle, Data: value}},
	}})
}

// notifyHandler scripts the round-trips Notifications makes for a healthy
// registration: GetHandle → handle 1, SymbolInfo → a 4-byte DINT entry for
// name, ADD → addResp. Every ADD payload is checked against want inside the
// handler (t.Errorf is goroutine-safe; t.Fatalf is not).
func notifyHandler(t *testing.T, name string, want ads.AddDevNoteRequest, addResp []byte) func(hdr ads.Header, payload []byte) *fakeResp {
	t.Helper()
	return func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdOpenPort:
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		case ads.CmdRead:
			group, _, _, tail := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				if string(tail) != name {
					t.Errorf("GetHandle name = %q, want %q", tail, name)
				}
				return &fakeResp{payload: readDataPayload([]byte{1, 0, 0, 0})}
			case ads.IGrpSymInfoByNameEx:
				if string(tail) != name {
					t.Errorf("SymbolInfo name = %q, want %q", tail, name)
				}
				return &fakeResp{payload: readDataPayload(symInfoBlob(name, 1, 4, ads.DTDInt))}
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

// recvSample receives one sample from ch, failing the test on timeout.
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
		TransMode: ads.TransServerCycle,
		CycleTime: 100000, // 10ms in 100ns wire units
	}
	c, push := newPushFake(t, time.Second, notifyHandler(t, "MAIN.nCounter", want, addDevNoteResp(0, 77)))
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	h, ch, err := c.Notifications("MAIN.nCounter", ads.TransServerCycle, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	if h != 77 {
		t.Fatalf("handle = %d, want 77", h)
	}

	// A sample for the registered handle arrives with its value and
	// timestamp.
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

	// A malformed push is dropped; the reader stays alive and the next
	// valid push is still delivered.
	push(0xdead, []byte{1, 2, 3})
	push(0xdead, pushSample(77, []byte{43, 0, 0, 0}))
	s = recvSample(t, ch)
	if string(s.Value) != "\x2b\x00\x00\x00" {
		t.Errorf("sample value after malformed push = %v, want 43", s.Value)
	}

	// A sample for an unknown handle is dropped; the next known sample
	// still arrives (frames are processed in write order).
	push(0xdead, pushSample(999, []byte{9, 9, 9, 9}))
	push(0xdead, pushSample(77, []byte{44, 0, 0, 0}))
	s = recvSample(t, ch)
	if string(s.Value) != "\x2c\x00\x00\x00" {
		t.Errorf("sample value after unknown-handle push = %v, want 44", s.Value)
	}
}

func TestNotificationsOnCha(t *testing.T) {
	// ONCHA mode sends CycleTime = 0 (the field is a change filter the
	// client does not use); the server ignores it in this mode.
	want := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   1,
		CbSample:  4,
		TransMode: ads.TransServerOnCha,
	}
	c, push := newPushFake(t, time.Second, notifyHandler(t, "MAIN.byFlag", want, addDevNoteResp(0, 78)))
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	h, ch, err := c.Notifications("MAIN.byFlag", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	push(0xdead, pushSample(h, []byte{1}))
	s := recvSample(t, ch)
	if string(s.Value) != "\x01" {
		t.Errorf("sample value = %v, want 1", s.Value)
	}

	// A negative cycle time is rejected before any request goes out.
	if _, _, err := c.Notifications("MAIN.byFlag", ads.TransServerOnCha, -time.Second); err == nil {
		t.Fatal("negative cycle time: err = nil, want error")
	}
}

func TestNotificationsErrors(t *testing.T) {
	t.Run("UnknownSymbol", func(t *testing.T) {
		var addSeen bool
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			switch hdr.CmdId {
			case ads.CmdOpenPort:
				return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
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
		if err := c.OpenPort(); err != nil {
			t.Fatalf("OpenPort: %v", err)
		}
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		_, _, err := c.Notifications("MAIN.nope", ads.TransServerCycle, time.Millisecond)
		if !errors.Is(err, ads.ErrSymbolNotFound) {
			t.Fatalf("Notifications: err = %v, want ErrSymbolNotFound", err)
		}
		if addSeen {
			t.Error("ADD sent despite unknown symbol")
		}
	})

	t.Run("AddPayloadError", func(t *testing.T) {
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			switch hdr.CmdId {
			case ads.CmdOpenPort:
				return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
			case ads.CmdRead:
				group, _, _, _ := parseReadReq(t, payload)
				switch group {
				case ads.IGrpSymHndByName:
					return &fakeResp{payload: readDataPayload([]byte{1, 0, 0, 0})}
				case ads.IGrpSymInfoByNameEx:
					return &fakeResp{payload: readDataPayload(symInfoBlob("MAIN.nCounter", 1, 4, ads.DTDInt))}
				}
			case ads.CmdAddDevNote:
				return &fakeResp{payload: addDevNoteResp(ads.ErrInvalidWatchSize.Code, 0)}
			}
			return nil
		})
		if err := c.OpenPort(); err != nil {
			t.Fatalf("OpenPort: %v", err)
		}
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		_, _, err := c.Notifications("MAIN.nCounter", ads.TransServerCycle, time.Millisecond)
		if !errors.Is(err, ads.ErrInvalidWatchSize) {
			t.Fatalf("Notifications: err = %v, want ErrInvalidWatchSize", err)
		}
	})

	t.Run("AddHeaderError", func(t *testing.T) {
		// The router rejects the ADD at the header level (ErrorCode);
		// request returns it before the payload is parsed.
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			switch hdr.CmdId {
			case ads.CmdOpenPort:
				return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
			case ads.CmdRead:
				group, _, _, _ := parseReadReq(t, payload)
				switch group {
				case ads.IGrpSymHndByName:
					return &fakeResp{payload: readDataPayload([]byte{1, 0, 0, 0})}
				case ads.IGrpSymInfoByNameEx:
					return &fakeResp{payload: readDataPayload(symInfoBlob("MAIN.nCounter", 1, 4, ads.DTDInt))}
				}
			case ads.CmdAddDevNote:
				return &fakeResp{code: ads.ErrPortNotRegistered.Code, payload: addDevNoteResp(0, 77)}
			}
			return nil
		})
		if err := c.OpenPort(); err != nil {
			t.Fatalf("OpenPort: %v", err)
		}
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		_, _, err := c.Notifications("MAIN.nCounter", ads.TransServerCycle, time.Millisecond)
		if !errors.Is(err, ads.ErrPortNotRegistered) {
			t.Fatalf("Notifications: err = %v, want ErrPortNotRegistered", err)
		}
	})

	t.Run("AddResponseWithoutHandle", func(t *testing.T) {
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			switch hdr.CmdId {
			case ads.CmdOpenPort:
				return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
			case ads.CmdRead:
				group, _, _, _ := parseReadReq(t, payload)
				switch group {
				case ads.IGrpSymHndByName:
					return &fakeResp{payload: readDataPayload([]byte{1, 0, 0, 0})}
				case ads.IGrpSymInfoByNameEx:
					return &fakeResp{payload: readDataPayload(symInfoBlob("MAIN.nCounter", 1, 4, ads.DTDInt))}
				}
			case ads.CmdAddDevNote:
				return &fakeResp{payload: resultPayload(0)} // success shape without hNotify
			}
			return nil
		})
		if err := c.OpenPort(); err != nil {
			t.Fatalf("OpenPort: %v", err)
		}
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		_, _, err := c.Notifications("MAIN.nCounter", ads.TransServerCycle, time.Millisecond)
		if err == nil {
			t.Fatal("Notifications: err = nil, want error for handleless ADD response")
		}
	})
}

func TestDelNotification(t *testing.T) {
	want := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   1,
		CbSample:  4,
		TransMode: ads.TransServerCycle,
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
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	h, ch, err := c.Notifications("MAIN.nCounter", ads.TransServerCycle, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	if err := c.DelNotification(h); err != nil {
		t.Fatalf("DelNotification: %v", err)
	}
	if string(delPayload) != string(ads.DelDevNoteRequest{Handle: 77}.Encode()) {
		t.Errorf("DEL payload = %v, want handle 77", delPayload)
	}

	// The channel is closed and the registry entry gone.
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("channel still open after DelNotification")
		}
	case <-time.After(time.Second):
		t.Fatal("channel not closed after DelNotification")
	}
	c.notifyMu.Lock()
	n := len(c.notifies)
	c.notifyMu.Unlock()
	if n != 0 {
		t.Errorf("registry holds %d entries after DelNotification, want 0", n)
	}

	// An unknown handle answers ErrNotifyHandleInvalid — and its channel
	// comes down too (the server has no such notification either).
	c2 := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdOpenPort:
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		case ads.CmdDelDevNote:
			return &fakeResp{payload: resultPayload(ads.ErrNotifyHandleInvalid.Code)}
		}
		return nil
	})
	if err := c2.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c2.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ch2 := make(chan ads.Sample, notifyChanBuf)
	c2.notifyMu.Lock()
	c2.notifies[999] = ch2
	c2.notifyMu.Unlock()
	if err := c2.DelNotification(999); !errors.Is(err, ads.ErrNotifyHandleInvalid) {
		t.Fatalf("DelNotification unknown handle: err = %v, want ErrNotifyHandleInvalid", err)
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
	if err := c.DelNotification(77); !errors.Is(err, ads.ErrClosed) {
		t.Fatalf("DelNotification after Close: err = %v, want ads.ErrClosed", err)
	}
}

func TestNotificationsClose(t *testing.T) {
	want := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpSymValByHnd,
		IOffset:   1,
		CbSample:  4,
		TransMode: ads.TransServerOnCha,
	}
	c := newFakeClient(t, time.Second, notifyHandler(t, "MAIN.nCounter", want, addDevNoteResp(0, 77)))
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, ch, err := c.Notifications("MAIN.nCounter", ads.TransServerOnCha, 0)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Close closes every live channel: a ranging consumer ends.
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
	// White-box: register a channel directly and overflow it. The ring
	// policy drops the oldest undelivered sample, so after more than
	// notifyChanBuf deliveries exactly the newest notifyChanBuf samples
	// remain, in order.
	c := newFakeClient(t, time.Second, openPortHandler(testPort))
	ch := make(chan ads.Sample, notifyChanBuf)
	c.notifyMu.Lock()
	c.notifies[1] = ch
	c.notifyMu.Unlock()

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

	// Samples for unknown handles are dropped without panicking.
	c.deliverSample(ads.Sample{Handle: 2, Value: []byte{1}})
}

func TestPushDoesNotDisturbRequest(t *testing.T) {
	// A push whose InvokeId collides with the pending request's must not
	// be delivered to the waiter: the readLoop classifies 0x08 by cmdId
	// first (AmsConnection.cpp:426-429). The handler holds the response
	// back until the test has emitted the colliding push, so a misrouted
	// push would corrupt (or at least delay) the waiter.
	invokeCh := make(chan uint32, 1)
	c, push := newPushFake(t, 2*time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdOpenPort:
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		case ads.CmdRead:
			invokeCh <- hdr.InvokeId
			time.Sleep(50 * time.Millisecond)
			return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4})}
		}
		return nil
	})
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	ch := make(chan ads.Sample, notifyChanBuf)
	c.notifyMu.Lock()
	c.notifies[1] = ch
	c.notifyMu.Unlock()

	type readResult struct {
		data []byte
		err  error
	}
	resultCh := make(chan readResult, 1)
	go func() {
		data, err := c.ReadByHandle(1, 4)
		resultCh <- readResult{data, err}
	}()

	// Emit the push with the pending request's InvokeId while the request
	// is in flight.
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

	// The push itself was still delivered to its notification channel.
	s := recvSample(t, ch)
	if string(s.Value) != "\x07\x07\x07\x07" {
		t.Errorf("sample value = %v, want 7s", s.Value)
	}
}
