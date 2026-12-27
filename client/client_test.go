package client

import (
	"encoding/binary"
	"errors"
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

// handleLookupReq reshapes a 0xF003 lookup as CmdRead.
func handleLookupReq(hdr ads.Header, payload []byte) (ads.Header, []byte, bool) {
	if hdr.CmdId != ads.CmdReadWrite || len(payload) < 16 ||
		binary.LittleEndian.Uint32(payload[0:4]) != ads.IGrpSymHndByName {
		return hdr, nil, false
	}
	out := make([]byte, 12, 12+len(payload)-16)
	binary.LittleEndian.PutUint32(out[0:4], ads.IGrpSymHndByName)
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
			return &fakeResp{code: uint32(ads.ErrPortNotRegistered.Code)}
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
			binary.LittleEndian.PutUint32(p[0:4], uint32(ads.ErrSymbolNotFound.Code))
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
