package client

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Client tests over a scripted fake router.

const testPort = 30005

func mustTestNetId(t *testing.T) ads.NetId {
	t.Helper()
	n, err := ads.ParseNetId("192.168.100.10.1.1")
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	return n
}

// fakeResp is one scripted router answer.
// A nil answer stays silent (timeout tests).
type fakeResp struct {
	code         uint32        // header ErrorCode (router errors)
	payload      []byte        // response payload
	invokeId     *uint32       // override the echoed InvokeId (mismatch tests)
	delay        time.Duration // hold the response back before writing it
	stateRequest bool          // flag the answer as a request (protocol-error test)
}

// newFakeClient builds a Client over a fake router.
func newFakeClient(t *testing.T, timeout time.Duration, handle func(ads.Header, []byte) *fakeResp) *Client {
	t.Helper()
	c, _ := newPushFake(t, timeout, handle)
	return c
}

// silentHandler never answers requests.
func silentHandler(ads.Header, []byte) *fakeResp { return nil }

// readDataPayload builds a CmdRead success payload.
func readDataPayload(data []byte) []byte {
	p := make([]byte, 8, 8+len(data))
	binary.LittleEndian.PutUint32(p[0:4], 0)
	binary.LittleEndian.PutUint32(p[4:8], uint32(len(data)))
	return append(p, data...)
}

// parseReadReq parses a ReadRequest payload header.
func parseReadReq(t *testing.T, payload []byte) (group, offset, size uint32, tail []byte) {
	t.Helper()
	if len(payload) < 12 {
		t.Fatalf("read request too short: %d", len(payload))
	}
	group = binary.LittleEndian.Uint32(payload[0:4])
	offset = binary.LittleEndian.Uint32(payload[4:8])
	size = binary.LittleEndian.Uint32(payload[8:12])
	return group, offset, size, payload[12:]
}

// handleLookupReq reshapes a name-based symbol group
// (0xF003/0xF004/0xF009) sent as CmdReadWrite into the
// CmdRead shape handlers script: a 12-byte header plus
// the NUL-terminated name as tail. The terminator is
// kept — it is part of the wire contract.
func handleLookupReq(hdr ads.Header, payload []byte) (ads.Header, []byte, bool) {
	if hdr.CmdId != ads.CmdReadWrite || len(payload) < 16 {
		return hdr, nil, false
	}
	group := binary.LittleEndian.Uint32(payload[0:4])
	switch group {
	case ads.IGrpSymHndByName, ads.IGrpSymValByName, ads.IGrpSymInfoByNameEx:
	default:
		return hdr, nil, false
	}
	out := make([]byte, 12, 12+len(payload)-16)
	binary.LittleEndian.PutUint32(out[0:4], group)
	binary.LittleEndian.PutUint32(out[4:8], binary.LittleEndian.Uint32(payload[4:8]))
	binary.LittleEndian.PutUint32(out[8:12], binary.LittleEndian.Uint32(payload[8:12]))
	out = append(out, payload[16:]...)
	hdr.CmdId = ads.CmdRead
	return hdr, out, true
}

func TestReadMatching(t *testing.T) {
	value := []byte{42, 0, 0, 0}
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, offset, size, _ := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 1 || size != 4 {
				t.Errorf("read request = group %#x offset %d size %d, want group %#x offset 1 size 4",
					group, offset, size, ads.IGrpSymValByHnd)
			}
			if hdr.SourcePort != testPort {
				t.Errorf("SourcePort = %d, want %d", hdr.SourcePort, testPort)
			}
			if hdr.StateFlags != ads.StateFlagRequest {
				t.Errorf("StateFlags = %#x, want request", hdr.StateFlags)
			}
			return &fakeResp{payload: readDataPayload(value)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	data, err := c.ReadByHandle(1, 4)
	if err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	if string(data) != string(value) {
		t.Errorf("data = %v, want %v", data, value)
	}
}

func TestStaleResponseDiscarded(t *testing.T) {
	// Stale frames must be discarded, not delivered.
	var reqs int
	c := newFakeClient(t, 150*time.Millisecond, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			reqs++
			switch reqs {
			case 1:
				wrong := hdr.InvokeId + 1
				return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4}), invokeId: &wrong}
			default:
				return &fakeResp{payload: readDataPayload([]byte{9, 9, 9, 9})}
			}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	_, err := c.ReadByHandle(1, 4)
	if !errors.Is(err, ads.ErrSyncTimeout) {
		t.Fatalf("first read: err = %v, want ErrSyncTimeout", err)
	}

	// The queued stale frame is discarded here.
	data, err := c.ReadByHandle(1, 4)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	if string(data) != "\x09\x09\x09\x09" {
		t.Errorf("data = %v, want 9s", data)
	}
}

func TestNoResponseTimeout(t *testing.T) {
	c := newFakeClient(t, 100*time.Millisecond, silentHandler)
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	start := time.Now()
	_, err := c.ReadByHandle(1, 4)
	if !errors.Is(err, ads.ErrSyncTimeout) {
		t.Fatalf("err = %v, want ErrSyncTimeout", err)
	}
	if elapsed := time.Since(start); elapsed < 90*time.Millisecond {
		t.Errorf("returned after %v, want ~100ms deadline", elapsed)
	}
}

func TestCloseDuringRequest(t *testing.T) {
	c := newFakeClient(t, 5*time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload([]byte{0}), delay: 300 * time.Millisecond}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		_, err := c.ReadByHandle(1, 1)
		errCh <- err
	}()

	time.Sleep(50 * time.Millisecond) // let the request go in flight
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-errCh:
		if !errors.Is(err, ads.ErrClosed) {
			t.Fatalf("in-flight read: err = %v, want ads.ErrClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight read did not return after Close")
	}
}

func TestOperationsAfterClose(t *testing.T) {
	c := newFakeClient(t, time.Second, silentHandler)
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if _, err := c.ReadByHandle(1, 4); !errors.Is(err, ads.ErrClosed) {
		t.Errorf("ReadByHandle after close: err = %v, want ads.ErrClosed", err)
	}
	if err := c.WriteByHandle(1, []byte{0}); !errors.Is(err, ads.ErrClosed) {
		t.Errorf("WriteByHandle after close: err = %v, want ads.ErrClosed", err)
	}
	if _, err := c.ReadState(); !errors.Is(err, ads.ErrClosed) {
		t.Errorf("ReadState after close: err = %v, want ads.ErrClosed", err)
	}
	// Close is idempotent.
	if err := c.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestHeaderErrorCode(t *testing.T) {
	// Router errors arrive in the header ErrorCode.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{code: ads.ErrPortNotRegistered.Code}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, err := c.ReadByHandle(1, 4)
	if !errors.Is(err, ads.ErrPortNotRegistered) {
		t.Fatalf("err = %v, want ErrPortNotRegistered", err)
	}
}

func TestPayloadResultError(t *testing.T) {
	// Data errors arrive in the payload Result.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			p := make([]byte, 8)
			binary.LittleEndian.PutUint32(p[0:4], ads.ErrSymbolNotFound.Code)
			return &fakeResp{payload: p}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, err := c.ReadByHandle(1, 4)
	if !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Fatalf("err = %v, want ErrSymbolNotFound", err)
	}
}

func TestNextInvokeIdSkipsZero(t *testing.T) {
	c := newFakeClient(t, time.Second, silentHandler)
	c.invokeId = ^uint32(0) // wrap on the next call
	if got := c.nextInvokeId(); got != 1 {
		t.Errorf("nextInvokeId after wrap = %d, want 1", got)
	}
	c.invokeId = 7
	if got := c.nextInvokeId(); got != 8 {
		t.Errorf("nextInvokeId = %d, want 8", got)
	}
}

func TestStateFlagsMismatch(t *testing.T) {
	// Non-response frames are protocol errors.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			// A peer answering with the REQUEST flag set.
			return &fakeResp{payload: readDataPayload([]byte{0}), stateRequest: true}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, err := c.ReadByHandle(1, 4)
	if !errors.Is(err, ads.ErrSyncResInvalid) {
		t.Fatalf("err = %v, want ErrSyncResInvalid", err)
	}
}

// newClient wires conn in and starts its readLoop.
func newClient(conn net.Conn, timeout time.Duration) *Client {
	c := NewClient()
	c.timeout = timeout
	c.conn = conn
	go c.readLoop(conn)
	return c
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

func TestConnectClearsOldTargetState(t *testing.T) {
	// Re-Connecting drops the old target's caches.
	var handleReqs int
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSymHndByName {
				handleReqs++
				return &fakeResp{payload: readDataPayload([]byte{7, 0, 0, 0})}
			}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if h, err := c.CreateHandle("MAIN.a"); err != nil || h != 7 {
		t.Fatalf("CreateHandle: h = %d, err = %v", h, err)
	}
	if h, err := c.CreateHandle("MAIN.a"); err != nil || h != 7 {
		t.Fatalf("cached CreateHandle: h = %d, err = %v", h, err)
	}
	if handleReqs != 1 {
		t.Fatalf("handle lookups sent = %d, want 1 (second must hit the cache)", handleReqs)
	}

	// A live notification belongs to the old target.
	ch := make(chan ads.Sample, notifyChanBuf)
	c.stateMu.Lock()
	c.notifies[7] = ch
	c.stateMu.Unlock()

	if err := c.Connect(mustTestNetId(t).String(), 852); err != nil {
		t.Fatalf("re-Connect: %v", err)
	}
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("notification channel still open after re-Connect")
		}
	default:
		t.Fatal("notification channel not closed after re-Connect")
	}
	c.stateMu.Lock()
	n := len(c.notifies)
	c.stateMu.Unlock()
	if n != 0 {
		t.Errorf("registry holds %d entries after re-Connect, want 0", n)
	}
	// The handle cache is cleared too.
	if h, err := c.CreateHandle("MAIN.a"); err != nil || h != 7 {
		t.Fatalf("CreateHandle after re-Connect: h = %d, err = %v", h, err)
	}
	if handleReqs != 2 {
		t.Errorf("handle lookups sent = %d, want 2 (cache cleared by re-Connect)", handleReqs)
	}
}

// startTCPRouter runs a minimal router fake on addr.
// Silent mode answers nothing (timeout tests).
func startTCPRouter(t *testing.T, addr string, port uint16, silent bool) string {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("listen %s: %v", addr, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	routNetId := mustTestNetId(t)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				br := bufio.NewReader(conn)
				if !silent {
					// The PortConnect handshake precedes any AoE frame.
					peek, err := br.Peek(6)
					if err == nil && ads.IsPortConnectRequest(peek) {
						if _, err := io.ReadFull(br, make([]byte, ads.PortConnectRequestSize-6)); err != nil {
							return
						}
						if _, err := conn.Write(ads.EncodePortConnectResponse(routNetId, port)); err != nil {
							return
						}
					}
				}
				// Consume and ignore any frames that follow.
				for {
					if _, _, err := ads.DecodeFrame(br); err != nil {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// --- dial family

func TestDialAndDialTimeout(t *testing.T) {
	addr := startTCPRouter(t, "127.0.0.1:0", 30001, false)
	routNetId := mustTestNetId(t)

	c, err := Dial(addr)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer c.Close()
	if got := c.LocalAddress(); got.Port != 30001 || got.NetId != routNetId {
		t.Errorf("LocalAddress = %+v, want port 30001 netId %v", got, routNetId)
	}

	c2, err := DialTimeout(addr, time.Second)
	if err != nil {
		t.Fatalf("DialTimeout: %v", err)
	}
	defer c2.Close()
	if got := c2.LocalAddress(); got.Port != 30001 {
		t.Errorf("DialTimeout LocalAddress port = %d, want 30001", got.Port)
	}

	// Connection refused: close the listener.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	dead := ln.Addr().String()
	_ = ln.Close()
	if _, err := Dial(dead); err == nil {
		t.Fatal("Dial to a closed port should fail")
	}

	// Silent router: the PortConnect handshake times out.
	silent := startTCPRouter(t, "127.0.0.1:0", 0, true)
	_, err = DialTimeout(silent, 100*time.Millisecond)
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("DialTimeout silent = %v, want a timeout error", err)
	}
}

func TestNewClient(t *testing.T) {
	// NewClient returns a struct without dialling.
	idle := NewClient()
	if got := idle.LocalAddress(); got.Port != 0 || got.NetId != (ads.NetId{}) {
		t.Errorf("LocalAddress before Connect = %+v, want the zero value", got)
	}
	if err := idle.Close(); err != nil {
		t.Errorf("Close without dial: %v", err)
	}

	// Connect dials the router and binds the target.
	// An empty NetId binds the router's own NetId.
	startTCPRouter(t, "127.0.0.1:48898", 30001, false)
	c := NewClient()
	defer c.Close()
	if err := c.Connect("", 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	want := mustTestNetId(t)
	if got := c.LocalAddress(); got.Port != 30001 || got.NetId != want {
		t.Errorf("LocalAddress = %+v, want port 30001 netId %v", got, want)
	}
}
