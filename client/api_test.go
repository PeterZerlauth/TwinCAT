package client

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// API-surface tests for the public client methods.

// --- fake payload builders

// okResult4 is a zero-result payload.
func okResult4() []byte { return make([]byte, 4) }

// writeErrPayload is an error-coded result payload.
func writeErrPayload(result uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b[0:4], result)
	return b
}

// readErrPayload is an error-coded read payload.
func readErrPayload(result uint32) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b[0:4], result)
	return b
}

// stateRespPayload builds a CmdReadState reply.
func stateRespPayload(adsState, devState uint16) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b[0:4], 0)
	binary.LittleEndian.PutUint16(b[4:6], adsState)
	binary.LittleEndian.PutUint16(b[6:8], devState)
	return b
}

// deviceInfoRespPayload builds a device-info reply.
func deviceInfoRespPayload(name string, version, revision uint8, build uint16) []byte {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint32(b[0:4], 0)
	b[4] = version
	b[5] = revision
	binary.LittleEndian.PutUint16(b[6:8], build)
	copy(b[8:24], name)
	return b
}

// symEntryBlob encodes one AdsSymbolEntry blob.
// 30-byte header plus NUL-terminated strings.
func symEntryBlob(name, typeName string, ioffset, size, dataType uint32) []byte {
	nameN := len(name) + 1
	typeN := len(typeName) + 1
	total := 30 + nameN + typeN + 1 // comment is empty: one NUL
	b := make([]byte, total)
	binary.LittleEndian.PutUint32(b[0:4], uint32(total))
	binary.LittleEndian.PutUint32(b[4:8], 0) // IGroup: unused on the wire here
	binary.LittleEndian.PutUint32(b[8:12], ioffset)
	binary.LittleEndian.PutUint32(b[12:16], size)
	binary.LittleEndian.PutUint32(b[16:20], dataType)
	binary.LittleEndian.PutUint32(b[20:24], 0) // Flags
	binary.LittleEndian.PutUint16(b[24:26], uint16(len(name)))
	binary.LittleEndian.PutUint16(b[26:28], uint16(len(typeName)))
	binary.LittleEndian.PutUint16(b[28:30], 0)
	copy(b[30:], name)
	b[30+len(name)] = 0
	off := 30 + nameN
	copy(b[off:], typeName)
	b[off+len(typeName)] = 0
	return b
}

// --- fakes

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

// newOpenFakeClient returns a connected fake client.
func newOpenFakeClient(t *testing.T, handle func(ads.Header, []byte) *fakeResp) *Client {
	t.Helper()
	c := newFakeClient(t, time.Second, handle)
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return c
}

// u32LE packs v as a little-endian u32.
func u32LE(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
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
	if got := c.LocalAddr(); got.Port != 30001 || got.NetId != routNetId {
		t.Errorf("LocalAddr = %+v, want port 30001 netId %v", got, routNetId)
	}

	c2, err := DialTimeout(addr, time.Second)
	if err != nil {
		t.Fatalf("DialTimeout: %v", err)
	}
	defer c2.Close()
	if got := c2.LocalAddr(); got.Port != 30001 {
		t.Errorf("DialTimeout LocalAddr port = %d, want 30001", got.Port)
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
	if got := idle.LocalAddr(); got.Port != 0 || got.NetId != (ads.NetId{}) {
		t.Errorf("LocalAddr before Connect = %+v, want the zero value", got)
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
	if got := c.LocalAddr(); got.Port != 30001 || got.NetId != want {
		t.Errorf("LocalAddr = %+v, want port 30001 netId %v", got, want)
	}
}

// --- connect

func TestConnectBindsTarget(t *testing.T) {
	// Every request addresses the device from Connect.
	want := mustTestNetId(t)
	var seenNetId ads.NetId
	var seenPort uint16
	c := newFakeClient(t, time.Second, func(hdr ads.Header, _ []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			seenNetId, seenPort = hdr.TargetNetId, hdr.TargetPort
			return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4})}
		}
		return nil
	})
	if err := c.Connect(want.String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ReadByHandle(1, 4); err != nil {
		t.Fatalf("ReadByHandle: %v", err)
	}
	if seenNetId != want {
		t.Errorf("request TargetNetId = %v, want %v", seenNetId, want)
	}
	if seenPort != 851 {
		t.Errorf("request TargetPort = %d, want 851", seenPort)
	}
}

func TestConnectBadNetId(t *testing.T) {
	c := newFakeClient(t, time.Second, silentHandler)
	if err := c.Connect("not-a-net-id", 851); err == nil {
		t.Fatal("Connect with a bad NetId: err = nil, want error")
	}
	// A failed Connect leaves the client unbound.
	if _, err := c.GetState(); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("GetState after failed Connect: err = %v, want ads.ErrNotConnected", err)
	}
}

func TestOperationsRequireConnect(t *testing.T) {
	// Without Connect, device operations fail.
	c := newFakeClient(t, time.Second, silentHandler)
	if _, err := c.ReadByHandle(1, 4); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadByHandle unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadRaw(ads.IGrpSymValByHnd, 1, 4); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadRaw unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if err := c.WriteRaw(ads.IGrpSymValByHnd, 1, nil); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("WriteRaw unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadWrite(ads.IGrpSymValByHnd, 1, 4, nil); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadWrite unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadWriteByHandle(1, 4, nil); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadWriteByHandle unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.GetState(); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("GetState unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if err := c.SetState(State{AdsState: ads.StateRun}); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("SetState unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if err := c.DownloadSymbols(nil); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("DownloadSymbols unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadDeviceInfo(); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadDeviceInfo unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.CreateVariableHandle("MAIN.a"); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("CreateVariableHandle unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, _, err := c.Notifications("MAIN.a", ads.TransServerOnCha, 0); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("Notifications unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	// Router-local operations need no target.
	if c.LocalAddr().Port != testPort {
		t.Errorf("LocalAddr without Connect = %d, want %d", c.LocalAddr().Port, testPort)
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
	if h, err := c.CreateVariableHandle("MAIN.a"); err != nil || h != 7 {
		t.Fatalf("CreateVariableHandle: h = %d, err = %v", h, err)
	}
	if h, err := c.CreateVariableHandle("MAIN.a"); err != nil || h != 7 {
		t.Fatalf("cached CreateVariableHandle: h = %d, err = %v", h, err)
	}
	if handleReqs != 1 {
		t.Fatalf("handle lookups sent = %d, want 1 (second must hit the cache)", handleReqs)
	}

	// A live notification belongs to the old target.
	ch := make(chan ads.Sample, notifyChanBuf)
	c.notifyMu.Lock()
	c.notifies[7] = ch
	c.notifyMu.Unlock()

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
	c.notifyMu.Lock()
	n := len(c.notifies)
	c.notifyMu.Unlock()
	if n != 0 {
		t.Errorf("registry holds %d entries after re-Connect, want 0", n)
	}
	// The handle cache is cleared too.
	if h, err := c.CreateVariableHandle("MAIN.a"); err != nil || h != 7 {
		t.Fatalf("CreateVariableHandle after re-Connect: h = %d, err = %v", h, err)
	}
	if handleReqs != 2 {
		t.Errorf("handle lookups sent = %d, want 2 (cache cleared by re-Connect)", handleReqs)
	}
}

func TestConnectAfterClose(t *testing.T) {
	c := newFakeClient(t, time.Second, silentHandler)
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); !errors.Is(err, ads.ErrClosed) {
		t.Errorf("Connect after Close: err = %v, want ads.ErrClosed", err)
	}
}

// --- device info

func TestDeviceInfoAPI(t *testing.T) {
	c := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadDeviceInfo {
			return &fakeResp{payload: deviceInfoRespPayload("TESTSERVER", 1, 2, 3)}
		}
		return nil
	})
	info, err := c.ReadDeviceInfo()
	if err != nil {
		t.Fatalf("ReadDeviceInfo: %v", err)
	}
	if info.Name != "TESTSERVER" || info.Version != 1 || info.Revision != 2 || info.Build != 3 {
		t.Errorf("DeviceInfo = %+v", info)
	}

	// Error result in the payload.
	c2 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadDeviceInfo {
			p := deviceInfoRespPayload("X", 1, 1, 1)
			binary.LittleEndian.PutUint32(p[0:4], uint32(ads.ErrServiceNotSupported.Code))
			return &fakeResp{payload: p}
		}
		return nil
	})
	if _, err := c2.ReadDeviceInfo(); !errors.Is(err, ads.ErrServiceNotSupported) {
		t.Errorf("ReadDeviceInfo error = %v, want ErrServiceNotSupported", err)
	}

	// Too-short payload: parse error.
	c3 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadDeviceInfo {
			return &fakeResp{payload: []byte{1, 2, 3}}
		}
		return nil
	})
	if _, err := c3.ReadDeviceInfo(); err == nil {
		t.Fatal("ReadDeviceInfo short payload should fail")
	}
}

// --- state

func TestStateAPI(t *testing.T) {
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdReadState:
			return &fakeResp{payload: stateRespPayload(ads.StateRun, 0)}
		case ads.CmdWriteControl:
			if len(payload) != 8 ||
				binary.LittleEndian.Uint16(payload[0:2]) != ads.StateStop ||
				binary.LittleEndian.Uint16(payload[2:4]) != 0 ||
				binary.LittleEndian.Uint32(payload[4:8]) != 0 {
				t.Errorf("write-control payload = %v, want {StateStop, 0, 0}", payload)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	st, err := c.GetState()
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	if st.AdsState != ads.StateRun || st.DevState != 0 {
		t.Errorf("state = %+v, want {Run, 0}", st)
	}
	if err := c.SetState(State{AdsState: ads.StateStop}); err != nil {
		t.Fatalf("SetState: %v", err)
	}

	// Error results on both commands.
	c2 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdReadState:
			p := stateRespPayload(0, 0)
			binary.LittleEndian.PutUint32(p[0:4], uint32(ads.ErrDeviceError.Code))
			return &fakeResp{payload: p}
		case ads.CmdWriteControl:
			return &fakeResp{payload: writeErrPayload(uint32(ads.ErrDeviceError.Code))}
		}
		return nil
	})
	if _, err := c2.GetState(); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("GetState error = %v, want ErrDeviceError", err)
	}
	if err := c2.SetState(State{AdsState: ads.StateRun}); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("SetState error = %v, want ErrDeviceError", err)
	}

	// Too-short state payload: parse error.
	c3 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadState {
			return &fakeResp{payload: []byte{1, 2}}
		}
		return nil
	})
	if _, err := c3.GetState(); err == nil {
		t.Fatal("GetState short payload should fail")
	}
}

func TestSetStateWithData(t *testing.T) {
	// The data buffer rides after the 8-byte header.
	var got []byte
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWriteControl {
			got = append([]byte(nil), payload...)
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	data := []byte{1, 2, 3, 4, 5}
	if err := c.SetState(State{AdsState: ads.StateInit}, data...); err != nil {
		t.Fatalf("SetState with data: %v", err)
	}
	if len(got) != 8+len(data) {
		t.Fatalf("write-control payload = %v, want 8-byte header + %d data bytes", got, len(data))
	}
	if binary.LittleEndian.Uint16(got[0:2]) != ads.StateInit ||
		binary.LittleEndian.Uint16(got[2:4]) != 0 ||
		binary.LittleEndian.Uint32(got[4:8]) != uint32(len(data)) ||
		!bytes.Equal(got[8:], data) {
		t.Errorf("write-control payload = %v, want {StateInit, 0, %d} + data", got, len(data))
	}

	// Without data: 8-byte header, dataLen=0.
	got = nil
	if err := c.SetState(State{AdsState: ads.StateStop}); err != nil {
		t.Fatalf("SetState without data: %v", err)
	}
	if len(got) != 8 || binary.LittleEndian.Uint32(got[4:8]) != 0 {
		t.Errorf("no-data write-control payload = %v, want 8 bytes with dataLen 0", got)
	}

	// Error results propagate with data attached, too.
	c2 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWriteControl {
			return &fakeResp{payload: writeErrPayload(uint32(ads.ErrDeviceError.Code))}
		}
		return nil
	})
	if err := c2.SetState(State{AdsState: ads.StateStop}, 0xFF); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("SetState error = %v, want ErrDeviceError", err)
	}
}

// --- timeout

func TestTimeoutAPI(t *testing.T) {
	// Timeout returns the deadline; SetTimeout sets it.
	c := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadState {
			return &fakeResp{payload: stateRespPayload(ads.StateRun, 0), delay: 50 * time.Millisecond}
		}
		return nil
	})
	if c.Timeout() != time.Second {
		t.Errorf("Timeout = %s, want the fake's 1s", c.Timeout())
	}
	if err := c.SetTimeout(500 * time.Millisecond); err != nil {
		t.Fatalf("SetTimeout: %v", err)
	}
	if c.Timeout() != 500*time.Millisecond {
		t.Errorf("Timeout after SetTimeout = %s, want 500ms", c.Timeout())
	}
	// The new deadline governs later requests.
	if _, err := c.GetState(); err != nil {
		t.Fatalf("GetState within the new deadline: %v", err)
	}

	// Non-positive timeouts are rejected.
	if err := c.SetTimeout(0); err == nil {
		t.Error("SetTimeout(0) should fail")
	}
	if err := c.SetTimeout(-time.Second); err == nil {
		t.Error("SetTimeout(-1s) should fail")
	}
	if c.Timeout() != 500*time.Millisecond {
		t.Errorf("Timeout after rejected SetTimeout = %s, want 500ms", c.Timeout())
	}

	// A response slower than the deadline times out.
	c2 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdReadState {
			return &fakeResp{payload: stateRespPayload(ads.StateRun, 0), delay: 300 * time.Millisecond}
		}
		return nil
	})
	if err := c2.SetTimeout(20 * time.Millisecond); err != nil {
		t.Fatalf("SetTimeout: %v", err)
	}
	if _, err := c2.GetState(); !errors.Is(err, ads.ErrSyncTimeout) {
		t.Errorf("GetState past the deadline = %v, want ErrSyncTimeout", err)
	}

	// After Close, SetTimeout reports ErrClosed.
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.SetTimeout(time.Second); !errors.Is(err, ads.ErrClosed) {
		t.Errorf("SetTimeout after Close = %v, want ads.ErrClosed", err)
	}
}

// --- handle resolution and caching

func TestHandleAPI(t *testing.T) {
	var hits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, tail := parseReadReq(t, payload)
		if group != ads.IGrpSymHndByName {
			return nil
		}
		atomic.AddInt32(&hits, 1)
		switch string(tail) {
		case "MAIN.good\x00":
			return &fakeResp{payload: readDataPayload(u32LE(7))}
		default:
			return &fakeResp{payload: readErrPayload(uint32(ads.ErrSymbolNotFound.Code))}
		}
	})

	h, err := c.CreateVariableHandle("MAIN.good")
	if err != nil || h != 7 {
		t.Fatalf("CreateVariableHandle = %d, %v; want 7", h, err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("handle lookups on the wire = %d, want 1", hits)
	}
	// Cached: no second wire hit.
	if h, err = c.CreateVariableHandle("MAIN.good"); err != nil || h != 7 {
		t.Fatalf("cached CreateVariableHandle = %d, %v", h, err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Errorf("cached CreateVariableHandle hit the wire (%d hits)", hits)
	}

	// Empty name fails without a wire hit.
	if _, err := c.CreateVariableHandle(""); err == nil {
		t.Fatal("CreateVariableHandle(\"\") should fail")
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Errorf("CreateVariableHandle(\"\") hit the wire (%d hits)", hits)
	}

	// An unknown name invalidates only that name.
	if _, err := c.CreateVariableHandle("MAIN.bad"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("CreateVariableHandle unknown = %v, want ErrSymbolNotFound", err)
	}

	// DeleteVariableHandle clears the cache entry.
	rel := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(u32LE(7))}
		case ads.CmdWrite:
			group, offset, size, data := parseReadReq(t, payload)
			if group != ads.IGrpSymReleaseHnd || offset != 0 || size != 4 || len(data) != 4 ||
				binary.LittleEndian.Uint32(data) != 7 {
				t.Errorf("release request = group %#x offset %d size %d data %v", group, offset, size, data)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	if err := rel.DeleteVariableHandle(7); err != nil {
		t.Fatalf("DeleteVariableHandle: %v", err)
	}

	// DeleteVariableHandle error result propagates.
	relErr := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			return &fakeResp{payload: writeErrPayload(uint32(ads.ErrSymbolNotFound.Code))}
		}
		return nil
	})
	if err := relErr.DeleteVariableHandle(9); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("DeleteVariableHandle error = %v, want ErrSymbolNotFound", err)
	}
}

// --- symbol listing

func TestListSymbolsAPI(t *testing.T) {
	blob := append(symEntryBlob("MAIN.a", "DINT", 1, 4, ads.DTDInt),
		symEntryBlob("MAIN.b", "BOOL", 2, 1, ads.DTBool)...)

	var handleHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymUploadInfo:
			info := make([]byte, 8)
			binary.LittleEndian.PutUint32(info[0:4], 2) // count
			binary.LittleEndian.PutUint32(info[4:8], uint32(len(blob)))
			return &fakeResp{payload: readDataPayload(info)}
		case ads.IGrpSymUpload:
			return &fakeResp{payload: readDataPayload(blob)}
		case ads.IGrpSymHndByName:
			atomic.AddInt32(&handleHits, 1)
			return &fakeResp{payload: readDataPayload(u32LE(1))}
		}
		return nil
	})

	entries, err := c.ListSymbols()
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("ListSymbols = %d entries, want 2", len(entries))
	}
	if entries[0].Name != "MAIN.a" || entries[0].Type != "DINT" ||
		entries[0].IOffset != 1 || entries[0].Size != 4 || entries[0].DataType != ads.DTDInt {
		t.Errorf("entry 0 = %+v", entries[0])
	}
	if entries[1].Name != "MAIN.b" || entries[1].IOffset != 2 || entries[1].Size != 1 {
		t.Errorf("entry 1 = %+v", entries[1])
	}

	// The listing populated the caches.
	if h, err := c.CreateVariableHandle("MAIN.a"); err != nil || h != 1 {
		t.Fatalf("cached CreateVariableHandle = %d, %v", h, err)
	}
	if atomic.LoadInt32(&handleHits) != 0 {
		t.Errorf("ListSymbols did not populate the handle cache (%d wire hits)", handleHits)
	}

	// Empty table: blobSize 0 short-circuits to nil, nil.
	empty := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymUploadInfo {
			return nil
		}
		info := make([]byte, 8) // count 0, blobSize 0
		return &fakeResp{payload: readDataPayload(info)}
	})
	got, err := empty.ListSymbols()
	if err != nil || got != nil {
		t.Errorf("ListSymbols empty = %v, %v; want nil, nil", got, err)
	}

	// Error result and short info payload.
	badInfo := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymUploadInfo {
			return nil
		}
		return &fakeResp{payload: readErrPayload(uint32(ads.ErrDeviceError.Code))}
	})
	if _, err := badInfo.ListSymbols(); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("ListSymbols error = %v, want ErrDeviceError", err)
	}

	shortInfo := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymUploadInfo {
			return nil
		}
		return &fakeResp{payload: readDataPayload([]byte{1, 2, 3})} // < 8 bytes
	})
	if _, err := shortInfo.ListSymbols(); err == nil {
		t.Fatal("ListSymbols short info should fail")
	}
}

// --- symbol info and typed I/O

func TestSymbolInfoAndTypedIO(t *testing.T) {
	blob := symEntryBlob("MAIN.n", "DINT", 2, 4, ads.DTDInt)
	value := []byte{42, 0, 0, 0}

	var infoHits, writeHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				atomic.AddInt32(&infoHits, 1)
				return &fakeResp{payload: readDataPayload(blob)}
			case ads.IGrpSymValByHnd:
				return &fakeResp{payload: readDataPayload(value)}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 2 {
				t.Errorf("write = group %#x offset %d, want 0xF005 offset 2", group, offset)
				return &fakeResp{payload: writeErrPayload(uint32(ads.ErrDeviceError.Code))}
			}
			atomic.AddInt32(&writeHits, 1)
			if len(data) != 4 || binary.LittleEndian.Uint32(data) != 9 {
				t.Errorf("write data = %v, want int32(9)", data)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	entry, err := c.SymbolInfo("MAIN.n")
	if err != nil {
		t.Fatalf("SymbolInfo: %v", err)
	}
	if entry.Name != "MAIN.n" || entry.Type != "DINT" || entry.IOffset != 2 ||
		entry.Size != 4 || entry.DataType != ads.DTDInt {
		t.Errorf("SymbolInfo = %+v", entry)
	}
	if atomic.LoadInt32(&infoHits) != 1 {
		t.Errorf("SymbolInfo wire hits = %d, want 1", infoHits)
	}

	// Read uses the cached info.
	v, err := c.Read("MAIN.n")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if n, ok := v.(int32); !ok || n != 42 {
		t.Errorf("Read = %#v, want int32(42)", v)
	}
	if atomic.LoadInt32(&infoHits) != 1 {
		t.Errorf("Read refetched info (hits = %d)", infoHits)
	}

	// Write encodes int32(9) and writes by handle.
	if err := c.Write("MAIN.n", int32(9)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Errorf("Write wire hits = %d, want 1", writeHits)
	}

	// A wrong Go type fails before the wire.
	if err := c.Write("MAIN.n", "not an int"); err == nil {
		t.Error("Write with a string for DINT should fail")
	}

	// Empty name fails before any wire traffic.
	if _, err := c.SymbolInfo(""); err == nil {
		t.Error("SymbolInfo(\"\") should fail")
	}

	// Empty info blob: "no symbol info" error.
	emptyInfo := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(1))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(nil)}
		}
		return nil
	})
	if _, err := emptyInfo.SymbolInfo("MAIN.x"); err == nil {
		t.Error("SymbolInfo with an empty blob should fail")
	}
}

// --- data type discovery

func TestDataTypeAPI(t *testing.T) {
	// DataTypes reports sorted, deduplicated codes.
	blob := append(symEntryBlob("MAIN.a", "DINT", 1, 4, ads.DTDInt),
		append(symEntryBlob("MAIN.b", "STRING", 2, 7, ads.DTString),
			symEntryBlob("MAIN.c", "DINT", 3, 4, ads.DTDInt)...)...)

	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymUploadInfo:
			info := make([]byte, 8)
			binary.LittleEndian.PutUint32(info[0:4], 3) // count
			binary.LittleEndian.PutUint32(info[4:8], uint32(len(blob)))
			return &fakeResp{payload: readDataPayload(info)}
		case ads.IGrpSymUpload:
			return &fakeResp{payload: readDataPayload(blob)}
		}
		return nil
	})

	got, err := c.DataTypes()
	if err != nil {
		t.Fatalf("DataTypes: %v", err)
	}
	if len(got) != 2 || got[0] != ads.DTDInt || got[1] != ads.DTString {
		t.Errorf("DataTypes = %#x, want [DINT STRING]", got)
	}

	// Empty table: no symbols, no types.
	empty := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymUploadInfo {
			return nil
		}
		return &fakeResp{payload: readDataPayload(make([]byte, 8))} // count 0
	})
	types, err := empty.DataTypes()
	if err != nil || len(types) != 0 {
		t.Errorf("DataTypes empty = %v, %v; want [], nil", types, err)
	}

	// Wire error propagates.
	bad := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymUploadInfo {
			return nil
		}
		return &fakeResp{payload: readErrPayload(uint32(ads.ErrDeviceError.Code))}
	})
	if _, err := bad.DataTypes(); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("DataTypes error = %v, want ErrDeviceError", err)
	}
}

// --- PLC string typed I/O

func TestStringTypedIO(t *testing.T) {
	greeting := []byte("hello\x00\x00") // "hello" + NUL + padding
	name := []byte{0x68, 0x00, 0x69, 0x00, 0x00, 0x00}
	greetingEntry := symEntryBlob("MAIN.greeting", "STRING", 1, 7, ads.DTString)
	nameEntry := symEntryBlob("MAIN.name", "WSTRING", 2, 6, ads.DTWString)

	var writeHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, tail := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				// 0xF003 lookups carry the name NUL-terminated.
				if string(tail) == "MAIN.name\x00" {
					return &fakeResp{payload: readDataPayload(u32LE(2))}
				}
				return &fakeResp{payload: readDataPayload(u32LE(1))}
			case ads.IGrpSymInfoByNameEx:
				// The server answers with the one entry for the name.
				if string(tail) == "MAIN.name" {
					return &fakeResp{payload: readDataPayload(nameEntry)}
				}
				return &fakeResp{payload: readDataPayload(greetingEntry)}
			case ads.IGrpSymValByHnd:
				_, offset, _, _ := parseReadReq(t, payload)
				if offset == 2 { // handle 2 → WSTRING value
					return &fakeResp{payload: readDataPayload(name)}
				}
				return &fakeResp{payload: readDataPayload(greeting)}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd {
				t.Errorf("write = group %#x, want 0xF005", group)
				return &fakeResp{payload: writeErrPayload(uint32(ads.ErrDeviceError.Code))}
			}
			atomic.AddInt32(&writeHits, 1)
			switch offset {
			case 1: // STRING buffer: "bye" + NUL + padding = 7 bytes
				if len(data) != 7 || string(data[:3]) != "bye" || data[3] != 0 {
					t.Errorf("STRING write data = %v, want \"bye\"+NUL+pad (7 bytes)", data)
				}
			case 2: // WSTRING buffer: "hi" UTF-16LE + NUL word = 6 bytes
				want := []byte{0x68, 0x00, 0x69, 0x00, 0x00, 0x00}
				if len(data) != 6 || !bytes.Equal(data, want) {
					t.Errorf("WSTRING write data = %v, want %v", data, want)
				}
			default:
				t.Errorf("write offset = %d, want handle 1 or 2", offset)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	// Read decodes the NUL-terminated buffers to Go strings.
	v, err := c.Read("MAIN.greeting")
	if err != nil {
		t.Fatalf("Read STRING: %v", err)
	}
	if s, ok := v.(string); !ok || s != "hello" {
		t.Errorf("Read STRING = %#v, want \"hello\"", v)
	}
	v, err = c.Read("MAIN.name")
	if err != nil {
		t.Fatalf("Read WSTRING: %v", err)
	}
	if s, ok := v.(string); !ok || s != "hi" {
		t.Errorf("Read WSTRING = %#v, want \"hi\"", v)
	}

	// Write encodes into the fixed buffer.
	if err := c.Write("MAIN.greeting", "bye"); err != nil {
		t.Fatalf("Write STRING: %v", err)
	}
	if err := c.Write("MAIN.name", "hi"); err != nil {
		t.Fatalf("Write WSTRING: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 2 {
		t.Errorf("Write wire hits = %d, want 2", writeHits)
	}

	// Over-long text fails before the wire.
	if err := c.Write("MAIN.greeting", "toolong!"); err == nil {
		t.Error("Write of an over-long STRING should fail")
	}
	// A wrong Go type fails before the wire.
	if err := c.Write("MAIN.name", int32(1)); err == nil {
		t.Error("Write of an int to a WSTRING should fail")
	}
	if atomic.LoadInt32(&writeHits) != 2 {
		t.Errorf("failed writes hit the wire (hits = %d, want 2)", writeHits)
	}
}

// TestBigTypeTypedIO drives BIGTYPE Read/Write.
// Reads return raw images; writes pass []byte.
func TestBigTypeTypedIO(t *testing.T) {
	value := []byte{0x01, 0x02, 0x03, 0x04}
	entry := symEntryBlob("MAIN.pt", "BIGTYPE", 1, 4, ads.DTBigType)

	var writeHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(1))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(entry)}
			case ads.IGrpSymValByHnd:
				return &fakeResp{payload: readDataPayload(value)}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd {
				t.Errorf("write = group %#x, want 0xF005", group)
				return &fakeResp{payload: writeErrPayload(uint32(ads.ErrDeviceError.Code))}
			}
			atomic.AddInt32(&writeHits, 1)
			if offset != 1 {
				t.Errorf("write offset = %d, want handle 1", offset)
			}
			if !bytes.Equal(data, []byte{5, 6, 7, 8}) {
				t.Errorf("BIGTYPE write data = %x, want 05060708", data)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	// Read decodes to the raw memory image.
	v, err := c.Read("MAIN.pt")
	if err != nil {
		t.Fatalf("Read BIGTYPE: %v", err)
	}
	b, ok := v.([]byte)
	if !ok {
		t.Fatalf("Read BIGTYPE = %T, want []byte", v)
	}
	if !bytes.Equal(b, value) {
		t.Errorf("Read BIGTYPE = %x, want %x", b, value)
	}

	// Write passes the raw image through, exact size.
	if err := c.Write("MAIN.pt", []byte{5, 6, 7, 8}); err != nil {
		t.Fatalf("Write BIGTYPE: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Errorf("Write wire hits = %d, want 1", writeHits)
	}

	// Wrong length or type fails before the wire.
	if err := c.Write("MAIN.pt", []byte{1, 2}); err == nil {
		t.Error("Write of a short BIGTYPE image should fail")
	}
	if err := c.Write("MAIN.pt", int32(1)); err == nil {
		t.Error("Write of an int to a BIGTYPE should fail")
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Errorf("failed writes hit the wire (hits = %d, want 1)", writeHits)
	}
}

// --- symbol download

func TestDownloadSymbolsAPI(t *testing.T) {
	entries := []ads.SymbolEntry{
		{IGroup: ads.IGrpSymValByHnd, IOffset: 1, Size: 4, DataType: ads.DTDInt, Name: "MAIN.a", Type: "DINT"},
		{IGroup: ads.IGrpSymValByHnd, IOffset: 2, Size: 1, DataType: ads.DTBool, Name: "MAIN.b", Type: "BOOL", Flags: ads.SymFlagReadOnly},
	}
	blob := ads.EncodeSymbolEntries(entries)

	// The blob rides to IGrpSymDownload at offset 0.
	// A success clears the symbol caches.
	var hits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdWrite:
			group, offset, size, data := parseReadReq(t, payload)
			if group != ads.IGrpSymDownload || offset != 0 ||
				size != uint32(len(blob)) || !bytes.Equal(data, blob) {
				t.Errorf("download request = group %#x offset %d size %d, data %v",
					group, offset, size, data)
			}
			return &fakeResp{payload: okResult4()}
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSymHndByName {
				atomic.AddInt32(&hits, 1)
				return &fakeResp{payload: readDataPayload(u32LE(1))}
			}
		}
		return nil
	})
	if _, err := c.CreateVariableHandle("MAIN.a"); err != nil {
		t.Fatalf("CreateVariableHandle: %v", err)
	}
	if err := c.DownloadSymbols(entries); err != nil {
		t.Fatalf("DownloadSymbols: %v", err)
	}
	if _, err := c.CreateVariableHandle("MAIN.a"); err != nil {
		t.Fatalf("CreateVariableHandle after download: %v", err)
	}
	if atomic.LoadInt32(&hits) != 2 {
		t.Errorf("handle lookups on the wire = %d, want 2 (download cleared the cache)", hits)
	}

	// An empty download still clears the caches.
	empty := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			group, _, size, data := parseReadReq(t, payload)
			if group != ads.IGrpSymDownload || size != 0 || len(data) != 0 {
				t.Errorf("empty download = group %#x size %d data %v", group, size, data)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	if err := empty.DownloadSymbols(nil); err != nil {
		t.Fatalf("DownloadSymbols(nil): %v", err)
	}

	// Error results propagate.
	c2 := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdWrite {
			return &fakeResp{payload: writeErrPayload(uint32(ads.ErrDeviceError.Code))}
		}
		return nil
	})
	if err := c2.DownloadSymbols(entries); !errors.Is(err, ads.ErrDeviceError) {
		t.Errorf("DownloadSymbols error = %v, want ErrDeviceError", err)
	}
}

// --- read by name

func TestReadByNameAPI(t *testing.T) {
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, tail := parseReadReq(t, payload)
		if group != ads.IGrpSymValByName {
			return nil
		}
		if string(tail) != "MAIN.n" {
			t.Errorf("read-by-name payload carries %q, want MAIN.n", tail)
		}
		return &fakeResp{payload: readDataPayload([]byte{42, 0, 0, 0})}
	})
	data, err := c.ReadByName("MAIN.n", 4)
	if err != nil {
		t.Fatalf("ReadByName: %v", err)
	}
	if len(data) != 4 || data[0] != 42 {
		t.Errorf("ReadByName = %v, want 42 LE", data)
	}

	if _, err := c.ReadByName("", 4); err == nil {
		t.Error(`ReadByName("") should fail`)
	}

	// Not-found result.
	nf := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymValByName {
			return nil
		}
		return &fakeResp{payload: readErrPayload(uint32(ads.ErrSymbolNotFound.Code))}
	})
	if _, err := nf.ReadByName("MAIN.x", 4); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadByName unknown = %v, want ErrSymbolNotFound", err)
	}

	// Response longer than requested: ErrInvalidSize.
	big := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpSymValByName {
			return nil
		}
		return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4, 5})} // size asked: 4
	})
	if _, err := big.ReadByName("MAIN.n", 4); !errors.Is(err, ads.ErrInvalidSize) {
		t.Errorf("ReadByName oversized = %v, want ErrInvalidSize", err)
	}
}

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
