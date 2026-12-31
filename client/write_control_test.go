package client

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// WriteControl tests on the fake router.

// TestWriteControl checks the request encoding and a
// zero Result response.
func TestWriteControl(t *testing.T) {
	var gotAdsState, gotDevState uint16
	var gotData []byte
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdWriteControl {
			return nil
		}
		if len(payload) < 8 {
			t.Fatalf("WriteControl payload = %x, want >= 8 bytes", payload)
		}
		gotAdsState = binary.LittleEndian.Uint16(payload[0:2])
		gotDevState = binary.LittleEndian.Uint16(payload[2:4])
		dataSize := binary.LittleEndian.Uint32(payload[4:8])
		if uint32(len(payload)-8) != dataSize {
			t.Errorf("data size field = %d, payload tail = %d bytes",
				dataSize, len(payload)-8)
		}
		gotData = append([]byte(nil), payload[8:]...)
		return &fakeResp{payload: resultPayload(0)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := c.WriteControl(ads.StateRun, 4, []byte{1, 2}); err != nil {
		t.Fatalf("WriteControl: %v", err)
	}
	if gotAdsState != ads.StateRun || gotDevState != 4 {
		t.Errorf("request states = (%d, %d), want (%d, 4)",
			gotAdsState, gotDevState, ads.StateRun)
	}
	if len(gotData) != 2 || gotData[0] != 1 || gotData[1] != 2 {
		t.Errorf("request data = %v, want [1 2]", gotData)
	}
}

// TestWriteControlDeviceReject: a non-zero payload
// Result surfaces as an error.
func TestWriteControlDeviceReject(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdWriteControl {
			return nil
		}
		return &fakeResp{payload: resultPayload(ads.ErrDeviceInvalidParam.Code)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	err := c.WriteControl(ads.StateReconfig, 25, nil)
	if !errors.Is(err, ads.ErrDeviceInvalidParam) {
		t.Fatalf("WriteControl: err = %v, want ErrDeviceInvalidParam", err)
	}
}

// TestWriteControlShortPayload: servers without a Result
// field may answer empty; that stays a success.
func TestWriteControlShortPayload(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdWriteControl {
			return nil
		}
		return &fakeResp{payload: []byte{0x01, 0x02}}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := c.WriteControl(ads.StateRun, 4, nil); err != nil {
		t.Fatalf("WriteControl: %v", err)
	}
}
