package client

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Reconfig tests on the fake router, mirroring the C++
// SysServAccess::Reconfig flows.

// sysServBlob hand-builds a packed 16-byte
// AdsSysServState; the restart counter rides in the
// flags field's high nibble (bits 8..11).
func sysServBlob(adsState, devState, counter uint16) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint16(b[0:2], adsState)
	binary.LittleEndian.PutUint16(b[2:4], devState)
	binary.LittleEndian.PutUint16(b[12:14], counter<<8)
	return b
}

// errFakeNet implements net.Error for the predicate test.
type errFakeNet struct{}

func (errFakeNet) Error() string   { return "fake net error" }
func (errFakeNet) Timeout() bool   { return false }
func (errFakeNet) Temporary() bool { return false }

// TestReconfig walks the happy path: state read,
// RECONFIG write, one poll seeing the bumped counter in
// CONFIG.
func TestReconfig(t *testing.T) {
	var reads int
	var wcAdsState, wcDevState uint16
	var wcSeen bool
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group != ads.IGrpSysServState {
				return nil
			}
			reads++
			if reads == 1 {
				return &fakeResp{payload: readDataPayload(sysServBlob(ads.StateRun, 4, 1))}
			}
			return &fakeResp{payload: readDataPayload(sysServBlob(ads.StateConfig, 4, 2))}
		case ads.CmdWriteControl:
			wcSeen = true
			if len(payload) < 8 {
				t.Fatalf("WriteControl payload = %x, want >= 8 bytes", payload)
			}
			wcAdsState = binary.LittleEndian.Uint16(payload[0:2])
			wcDevState = binary.LittleEndian.Uint16(payload[2:4])
			return &fakeResp{payload: resultPayload(0)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := c.Reconfig(2 * time.Second); err != nil {
		t.Fatalf("Reconfig: %v", err)
	}
	if !wcSeen || wcAdsState != ads.StateReconfig || wcDevState != 4 {
		t.Errorf("WriteControl = (state %d, dev %d, seen %v), want (%d, 4, true)",
			wcAdsState, wcDevState, wcSeen, ads.StateReconfig)
	}
	if reads != 2 {
		t.Errorf("state reads = %d, want 2 (initial + one poll)", reads)
	}
}

// TestReconfigDeviceReject: a device-level RECONFIG
// rejection propagates without polling.
func TestReconfigDeviceReject(t *testing.T) {
	var reads int
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSysServState {
				reads++
				return &fakeResp{payload: readDataPayload(sysServBlob(ads.StateRun, 4, 1))}
			}
		case ads.CmdWriteControl:
			return &fakeResp{payload: resultPayload(ads.ErrDeviceInvalidParam.Code)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	err := c.Reconfig(time.Second)
	if !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Fatalf("Reconfig: err = %v, want ErrDeviceInvalidParam", err)
	}
	if reads != 1 {
		t.Errorf("state reads = %d, want 1 (no polling after rejection)", reads)
	}
}

// TestReconfigInitialReadFails: the initial state read
// error propagates before any write.
func TestReconfigInitialReadFails(t *testing.T) {
	var wcSeen bool
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSysServState {
				return &fakeResp{payload: failedReadPayload(ads.ErrInvalidGroup.Code)}
			}
		case ads.CmdWriteControl:
			wcSeen = true
			return &fakeResp{payload: resultPayload(0)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	err := c.Reconfig(time.Second)
	if !errors.Is(err, ads.ErrInvalidGroup) {
		t.Fatalf("Reconfig: err = %v, want ErrInvalidGroup", err)
	}
	if wcSeen {
		t.Error("WriteControl sent despite a failed state read")
	}
}

// TestReconfigTimeout: a counter that never changes
// expires with ads.ErrDeviceTimeout.
func TestReconfigTimeout(t *testing.T) {
	var reads int
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSysServState {
				reads++
				return &fakeResp{payload: readDataPayload(sysServBlob(ads.StateRun, 4, 1))}
			}
		case ads.CmdWriteControl:
			return &fakeResp{payload: resultPayload(0)}
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	err := c.Reconfig(250 * time.Millisecond)
	if !errors.Is(err, ads.ErrDeviceTimeout) {
		t.Fatalf("Reconfig: err = %v, want ErrDeviceTimeout", err)
	}
	if reads < 3 {
		t.Errorf("state reads = %d, want >= 3 (initial + polls)", reads)
	}
}

// TestReconfigTolerantWriteTimeout: a lost RECONFIG
// write (no response) is tolerated; the poll still sees
// the restart.
func TestReconfigTolerantWriteTimeout(t *testing.T) {
	var reads int
	c := newFakeClient(t, 50*time.Millisecond, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			if group != ads.IGrpSysServState {
				return nil
			}
			reads++
			if reads == 1 {
				return &fakeResp{payload: readDataPayload(sysServBlob(ads.StateRun, 4, 1))}
			}
			return &fakeResp{payload: readDataPayload(sysServBlob(ads.StateConfig, 4, 2))}
		case ads.CmdWriteControl:
			return nil // the write is lost: stay silent
		}
		return nil
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := c.Reconfig(2 * time.Second); err != nil {
		t.Fatalf("Reconfig: %v", err)
	}
	if reads < 2 {
		t.Errorf("state reads = %d, want >= 2", reads)
	}
}

// TestReconfigTransientErr pins the connection-level
// failure predicate against device errors.
func TestReconfigTransientErr(t *testing.T) {
	transient := []error{
		ads.ErrSyncTimeout,
		ads.ErrClosed,
		ads.ErrNotConnected,
		io.ErrShortWrite,
		fmt.Errorf("client: write: %w", errFakeNet{}),
	}
	for _, err := range transient {
		if !reconfigTransientErr(err) {
			t.Errorf("reconfigTransientErr(%v) = false, want true", err)
		}
	}
	device := []error{
		ads.Check(ads.ErrDeviceInvalidParam.Code, "test"),
		ads.ErrDeviceTimeout,
		ads.ErrInvalidGroup,
		fmt.Errorf("plain failure"),
	}
	for _, err := range device {
		if reconfigTransientErr(err) {
			t.Errorf("reconfigTransientErr(%v) = true, want false", err)
		}
	}
}

// TestReconfigNonPositiveTimeout: the timeout is
// validated before anything hits the wire.
func TestReconfigNonPositiveTimeout(t *testing.T) {
	c := newFakeClient(t, time.Second, silentHandler)
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := c.Reconfig(0); err == nil {
		t.Error("Reconfig(0): err = nil, want error")
	}
	if err := c.Reconfig(-time.Second); err == nil {
		t.Error("Reconfig(-1s): err = nil, want error")
	}
}
