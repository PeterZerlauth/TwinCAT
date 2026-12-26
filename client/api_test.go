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
