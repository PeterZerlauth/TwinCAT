package client

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Device notifications on raw index groups:
// AddNotificationByIndex tests on the fake router.

// mustAddReq parses a 40-byte ADD request payload.
func mustAddReq(t *testing.T, payload []byte) ads.AddDevNoteRequest {
	t.Helper()
	if len(payload) != 40 {
		t.Fatalf("ADD payload = %d bytes, want 40", len(payload))
	}
	return ads.AddDevNoteRequest{
		IGroup:    binary.LittleEndian.Uint32(payload[0:4]),
		IOffset:   binary.LittleEndian.Uint32(payload[4:8]),
		CbSample:  binary.LittleEndian.Uint32(payload[8:12]),
		TransMode: binary.LittleEndian.Uint32(payload[12:16]),
		MaxDelay:  binary.LittleEndian.Uint32(payload[16:20]),
		CycleTime: binary.LittleEndian.Uint32(payload[20:24]),
	}
}

func TestNotificationByIndex(t *testing.T) {
	// Capture every ADD payload; the fake hands out a
	// distinct handle per ADD.
	var addPayloads [][]byte
	c, push := newPushFake(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdAddDevNote {
			return nil
		}
		addPayloads = append(addPayloads, append([]byte(nil), payload...))
		return &fakeResp{payload: addDevNoteResp(0, uint32(78+len(addPayloads)))}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// A cycle watch on a reserved group: the group and
	// offset ride as-is, plus the cycle time.
	h, ch, err := c.AddNotificationByIndex(ads.IGrpReserved4040, 0, 4,
		ads.TransServerCycle, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("AddNotificationByIndex: %v", err)
	}
	if h != 79 {
		t.Fatalf("handle = %d, want 79", h)
	}
	want := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpReserved4040,
		IOffset:   0,
		CbSample:  4,
		TransMode: uint32(ads.TransServerCycle),
		CycleTime: 100000, // 10ms in 100ns wire units
	}
	if got := mustAddReq(t, addPayloads[0]); got != want {
		t.Errorf("ADD request = %+v, want %+v", got, want)
	}

	// The registered handle's sample arrives.
	push(0xdead, pushSample(79, []byte{1, 0, 0, 0}))
	s := recvSample(t, ch)
	if s.Handle != 79 || string(s.Value) != "\x01\x00\x00\x00" {
		t.Errorf("sample = %+v, want handle 79, value 1", s)
	}

	// ONCHA with a sampling interval: the interval rides
	// too (raw sampling, AdsDef.h semantics).
	h2, _, err := c.AddNotificationByIndex(ads.IGrpReserved4040, 0, 4,
		ads.TransServerOnCha, 50*time.Millisecond)
	if err != nil {
		t.Fatalf("AddNotificationByIndex ONCHA: %v", err)
	}
	if h2 != 80 {
		t.Fatalf("handle = %d, want 80", h2)
	}
	wantOnCha := ads.AddDevNoteRequest{
		IGroup:    ads.IGrpReserved4040,
		IOffset:   0,
		CbSample:  4,
		TransMode: uint32(ads.TransServerOnCha),
		CycleTime: 500000, // 50ms in 100ns wire units
	}
	if got := mustAddReq(t, addPayloads[1]); got != wantOnCha {
		t.Errorf("ONCHA ADD request = %+v, want %+v", got, wantOnCha)
	}
}

func TestNotificationByIndexErrors(t *testing.T) {
	t.Run("ServerRejects", func(t *testing.T) {
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			if hdr.CmdId == ads.CmdAddDevNote {
				return &fakeResp{payload: resultPayload(ads.ErrInvalidGroup.Code)}
			}
			return nil
		})
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		_, _, err := c.AddNotificationByIndex(0x9999, 0, 4,
			ads.TransServerCycle, time.Millisecond)
		if !errors.Is(err, ads.ErrInvalidGroup) {
			t.Fatalf("AddNotificationByIndex: err = %v, want ErrInvalidGroup", err)
		}
	})

	t.Run("NegativeCycleTime", func(t *testing.T) {
		var addSeen bool
		c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
			if hdr.CmdId == ads.CmdAddDevNote {
				addSeen = true
			}
			return nil
		})
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		if _, _, err := c.AddNotificationByIndex(ads.IGrpReserved4040, 0, 4,
			ads.TransServerCycle, -time.Second); err == nil {
			t.Fatal("negative cycle time: err = nil, want error")
		}
		if addSeen {
			t.Error("ADD sent despite negative cycle time")
		}
	})
}
