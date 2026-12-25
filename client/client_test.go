package client

import (
	"encoding/binary"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// The tests below drive a Client against a scripted fake router over
// net.Pipe: every request frame the fake reads is answered (or not) by the
// test's handler, which sees the exact header and payload the client sent.
// The fake mirrors the real router's response header shape (target/source
// swapped, router NetId as source, ErrorCode carried in the header).

const testPort = 30005

func mustTestNetId(t *testing.T) ads.NetId {
	t.Helper()
	n, err := ads.ParseNetId("192.168.100.10.1.1")
	if err != nil {
		t.Fatalf("parse netid: %v", err)
	}
	return n
}

// fakeResp is one scripted router answer: a nil *fakeResp means "stay
// silent" (used for timeout tests).
type fakeResp struct {
	code         uint32        // header ErrorCode (router errors)
	payload      []byte        // response payload
	invokeId     *uint32       // override the echoed InvokeId (mismatch tests)
	delay        time.Duration // hold the response back before writing it
	stateRequest bool          // flag the answer as a request (protocol-error test)
}

// newFakeClient returns a Client wired to a scripted fake router. The
// handler runs on the fake's reader goroutine and inspects every request
// frame; t.Cleanup tears both ends down.
func newFakeClient(t *testing.T, timeout time.Duration, handle func(ads.Header, []byte) *fakeResp) *Client {
	t.Helper()
	c, _ := newPushFake(t, timeout, handle)
	return c
}

// openPortHandler answers CmdOpenPort with the given port and ignores
// everything else.
func openPortHandler(port uint16) func(ads.Header, []byte) *fakeResp {
	return func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdOpenPort {
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: port}.Encode()}
		}
		return nil
	}
}

// readDataPayload builds a CmdRead success payload: {result, length, data}.
func readDataPayload(data []byte) []byte {
	p := make([]byte, 8, 8+len(data))
	binary.LittleEndian.PutUint32(p[0:4], 0)
	binary.LittleEndian.PutUint32(p[4:8], uint32(len(data)))
	return append(p, data...)
}

// parseReadReq pulls the 12-byte ReadRequest header out of a request payload.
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

// parseReadWriteReq pulls the 16-byte ReadWriteRequest header out of a
// request payload; the write data follows it.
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

func TestOpenPort(t *testing.T) {
	c := newFakeClient(t, time.Second, openPortHandler(testPort))
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	addr := c.LocalAddr()
	if addr.Port != testPort {
		t.Errorf("port = %d, want %d", addr.Port, testPort)
	}
	want := mustTestNetId(t)
	if addr.NetId != want {
		t.Errorf("netId = %v, want %v", addr.NetId, want)
	}
}

func TestOpenPortIdempotent(t *testing.T) {
	var opens int
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdOpenPort {
			opens++
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		}
		return nil
	})
	if err := c.OpenPort(); err != nil {
		t.Fatalf("first OpenPort: %v", err)
	}
	if err := c.OpenPort(); err != nil {
		t.Fatalf("second OpenPort: %v", err)
	}
	if opens != 2 {
		t.Errorf("router saw %d opens, want 2", opens)
	}
	if c.LocalAddr().Port != testPort {
		t.Errorf("port = %d, want %d", c.LocalAddr().Port, testPort)
	}
}

func TestOpenPortExhausted(t *testing.T) {
	code := uint32(ads.ErrNoMoreQueues.Code)
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdOpenPort {
			return &fakeResp{
				code:    code,
				payload: ads.OpenPortResponse{Result: code}.Encode(),
			}
		}
		return nil
	})
	err := c.OpenPort()
	if !errors.Is(err, ads.ErrNoMoreQueues) {
		t.Fatalf("OpenPort error = %v, want ErrNoMoreQueues", err)
	}
	if c.LocalAddr().Port != 0 {
		t.Errorf("port = %d after failed open, want 0", c.LocalAddr().Port)
	}
}

func TestClosePort(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdOpenPort:
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		case ads.CmdClosePort:
			return &fakeResp{payload: ads.ResultResponse{Result: 0}.Encode()}
		}
		return nil
	})
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := c.ClosePort(); err != nil {
		t.Fatalf("ClosePort: %v", err)
	}
	if c.LocalAddr().Port != 0 {
		t.Errorf("port = %d after ClosePort, want 0", c.LocalAddr().Port)
	}
	// Closing a closed port is a no-op (no frame sent, no error).
	if err := c.ClosePort(); err != nil {
		t.Fatalf("second ClosePort: %v", err)
	}
}

func TestDataRequestRequiresPort(t *testing.T) {
	c := newFakeClient(t, time.Second, openPortHandler(testPort))
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, err := c.ReadByHandle(1, 4)
	if !errors.Is(err, ads.ErrPortNotOpen) {
		t.Fatalf("ReadByHandle without port: err = %v, want ErrPortNotOpen", err)
	}
}

func TestReadMatching(t *testing.T) {
	value := []byte{42, 0, 0, 0}
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdOpenPort:
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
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
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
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
	// The fake answers the first request with a mismatched InvokeId (a
	// stale frame, as after a timeout). The client must discard it, keep
	// waiting, time out — and still serve the next request correctly.
	var reqs int
	c := newFakeClient(t, 150*time.Millisecond, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdOpenPort:
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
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
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	_, err := c.ReadByHandle(1, 4)
	if !errors.Is(err, ads.ErrSyncTimeout) {
		t.Fatalf("first read: err = %v, want ErrSyncTimeout", err)
	}

	// The stale frame from request 1 is still queued; this request must
	// discard it and get its own answer.
	data, err := c.ReadByHandle(1, 4)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	if string(data) != "\x09\x09\x09\x09" {
		t.Errorf("data = %v, want 9s", data)
	}
}

func TestNoResponseTimeout(t *testing.T) {
	c := newFakeClient(t, 100*time.Millisecond, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdOpenPort {
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		}
		return nil // never answer data requests
	})
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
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
		case ads.CmdOpenPort:
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload([]byte{0}), delay: 300 * time.Millisecond}
		}
		return nil
	})
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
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
	c := newFakeClient(t, time.Second, openPortHandler(testPort))
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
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
	if _, err := c.GetState(); !errors.Is(err, ads.ErrClosed) {
		t.Errorf("GetState after close: err = %v, want ads.ErrClosed", err)
	}
	// Close is idempotent.
	if err := c.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestHeaderErrorCode(t *testing.T) {
	// Router errors arrive in the header ErrorCode (empty payload).
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdOpenPort:
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		case ads.CmdRead:
			return &fakeResp{code: uint32(ads.ErrPortNotRegistered.Code)}
		}
		return nil
	})
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, err := c.ReadByHandle(1, 4)
	if !errors.Is(err, ads.ErrPortNotRegistered) {
		t.Fatalf("err = %v, want ErrPortNotRegistered", err)
	}
}

func TestPayloadResultError(t *testing.T) {
	// Server data errors arrive in the payload Result; the header stays 0.
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdOpenPort:
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		case ads.CmdRead:
			p := make([]byte, 8)
			binary.LittleEndian.PutUint32(p[0:4], uint32(ads.ErrSymbolNotFound.Code))
			return &fakeResp{payload: p}
		}
		return nil
	})
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, err := c.ReadByHandle(1, 4)
	if !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Fatalf("err = %v, want ErrSymbolNotFound", err)
	}
}

func TestNextInvokeIdSkipsZero(t *testing.T) {
	c := newFakeClient(t, time.Second, openPortHandler(testPort))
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
	// A matched frame that is not flagged as a response is a protocol
	// error (ads.ErrSyncResInvalid).
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdOpenPort:
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		case ads.CmdRead:
			// A misbehaving peer answering with the REQUEST flag set.
			return &fakeResp{payload: readDataPayload([]byte{0}), stateRequest: true}
		}
		return nil
	})
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_, err := c.ReadByHandle(1, 4)
	if !errors.Is(err, ads.ErrSyncResInvalid) {
		t.Fatalf("err = %v, want ErrSyncResInvalid", err)
	}
}

// newClient wires conn into a fresh client and starts its readLoop — the
// scripted-fake entry point the tests in this package build clients with
// (production code reaches the same state via Dial/DialTimeout or the lazy
// connectRouter).
func newClient(conn net.Conn, timeout time.Duration) *Client {
	c := NewClient()
	c.timeout = timeout
	c.conn = conn
	go c.readLoop(conn)
	return c
}
