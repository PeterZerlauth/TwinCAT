package client_test

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
	"github.com/PeterZerlauth/TwinCAT/internal/client"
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

// newOpenFakeClient returns a connected fake client.
func newOpenFakeClient(t *testing.T, handle func(ads.Header, []byte) *fakeResp) *client.Client {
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
	if _, err := c.ReadState(); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadState after failed Connect: err = %v, want ads.ErrNotConnected", err)
	}
}

func TestOperationsRequireConnect(t *testing.T) {
	// Without Connect, device operations fail.
	c := newFakeClient(t, time.Second, silentHandler)
	if _, err := c.ReadByHandle(1, 4); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadByHandle unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.Read(ads.IGrpSymValByHnd, 1, 4); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("Read unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadByHandleInto(1, make([]byte, 4)); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadByHandleInto unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadByNameInto("MAIN.a", make([]byte, 4)); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadByNameInto unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if err := c.Write(ads.IGrpSymValByHnd, 1, nil); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("Write unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadWrite(ads.IGrpSymValByHnd, 1, 4, nil); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadWrite unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadWriteByHandle(1, 4, nil); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadWriteByHandle unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadWriteInto(ads.IGrpSymValByHnd, 1, nil, make([]byte, 4)); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadWriteInto unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadWriteByHandleInto(1, nil, make([]byte, 4)); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadWriteByHandleInto unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadState(); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadState unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if err := c.DownloadSymbols(nil); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("DownloadSymbols unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.ReadDeviceInfo(); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("ReadDeviceInfo unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, err := c.CreateHandle("MAIN.a"); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("CreateHandle unconnected: err = %v, want ads.ErrNotConnected", err)
	}
	if _, _, err := c.AddNotification("MAIN.a", ads.TransServerOnCha, 0); !errors.Is(err, ads.ErrNotConnected) {
		t.Errorf("AddNotification unconnected: err = %v, want ads.ErrNotConnected", err)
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
