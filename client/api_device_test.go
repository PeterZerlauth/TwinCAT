package client

import (
	"bytes"
	"encoding/binary"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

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
