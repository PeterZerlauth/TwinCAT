package client

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// EtherCAT tests on the fake router: the master list is
// served by the IO device state group (0x5000), the slave
// tables by groups 0x6/0x7/0x9.

// TestListECatMastersEmpty: a zero master count ends the
// list without further reads.
func TestListECatMastersEmpty(t *testing.T) {
	var reads int
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		reads++
		return &fakeResp{payload: readDataPayload(make([]byte, 4))}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	masters, err := c.ListECatMasters()
	if err != nil || masters != nil {
		t.Errorf("ListECatMasters = %+v, %v; want nil, nil", masters, err)
	}
	if reads != 1 {
		t.Errorf("reads = %d, want 1 (no per-master reads)", reads)
	}
}

// TestListECatMasters walks the full master discovery:
// count, ids, then type/name/netId per master.
func TestListECatMasters(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, offset, size, _ := parseReadReq(t, payload)
		switch {
		case group == ads.IGrpIoDeviceState && offset == ads.IoDevOffReadCount:
			cnt := make([]byte, 4)
			binary.LittleEndian.PutUint32(cnt, 1)
			return &fakeResp{payload: readDataPayload(cnt)}
		case group == ads.IGrpIoDeviceState && offset == ads.IoDevOffReadIds:
			// Element 0 repeats the count; ids start at 1.
			b := make([]byte, 4)
			binary.LittleEndian.PutUint16(b[0:2], 1)
			binary.LittleEndian.PutUint16(b[2:4], 1)
			return &fakeResp{payload: readDataPayload(b)}
		case group == ads.IGrpIoDeviceState+1 && offset == ads.IoDevOffReadDevType:
			b := make([]byte, 2)
			binary.LittleEndian.PutUint16(b, 0x0200)
			return &fakeResp{payload: readDataPayload(b)}
		case group == ads.IGrpIoDeviceState+1 && offset == ads.IoDevOffReadIds && size == 254:
			return &fakeResp{payload: readDataPayload([]byte("EK1100\x00"))}
		case group == ads.IGrpIoDeviceState+1 && offset == ads.IoDevOffReadNetId:
			// A relative net id: the client makes it
			// absolute against the connected target.
			return &fakeResp{payload: readDataPayload([]byte{0, 0, 0, 0, 1, 2})}
		}
		return &fakeResp{payload: failedReadPayload(ads.ErrInvalidGroup.Code)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	masters, err := c.ListECatMasters()
	if err != nil {
		t.Fatalf("ListECatMasters: %v", err)
	}
	if len(masters) != 1 {
		t.Fatalf("len(masters) = %d, want 1", len(masters))
	}
	m := masters[0]
	if m.DeviceID != 1 {
		t.Errorf("DeviceID = %d, want 1", m.DeviceID)
	}
	if m.DevType != 0x0200 {
		t.Errorf("DevType = %#x, want 0x200", m.DevType)
	}
	if m.Name != "EK1100" {
		t.Errorf("Name = %q, want %q", m.Name, "EK1100")
	}
	if want := "192.168.100.10.1.2"; m.NetId.String() != want {
		t.Errorf("NetId = %v, want %v", m.NetId, want)
	}
}

// TestListECatMastersBadCount: a count above 0xFFFF is
// rejected like in the C++ client.
func TestListECatMastersBadCount(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		cnt := make([]byte, 4)
		binary.LittleEndian.PutUint32(cnt, 0x10000)
		return &fakeResp{payload: readDataPayload(cnt)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ListECatMasters(); !errors.Is(err, ads.ErrInvalidData) {
		t.Errorf("err = %v, want ErrInvalidData", err)
	}
}

// TestReadECatSlavesEmpty: a zero slave count yields an
// empty list without address/state reads.
func TestReadECatSlavesEmpty(t *testing.T) {
	var reads int
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		reads++
		return &fakeResp{payload: readDataPayload(make([]byte, 4))}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	slaves, err := c.ReadECatSlaves()
	if err != nil || slaves != nil {
		t.Errorf("ReadECatSlaves = %+v, %v; want nil, nil", slaves, err)
	}
	if reads != 1 {
		t.Errorf("reads = %d, want 1 (no address/state reads)", reads)
	}
}

// TestReadECatSlaves decodes addresses and states in
// master order.
func TestReadECatSlaves(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, size, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpEcatCountSlave:
			cnt := make([]byte, 4)
			binary.LittleEndian.PutUint32(cnt, 2)
			return &fakeResp{payload: readDataPayload(cnt)}
		case ads.IGrpEcatSlaveAddresses:
			b := make([]byte, 4)
			binary.LittleEndian.PutUint16(b[0:2], 1001)
			binary.LittleEndian.PutUint16(b[2:4], 1002)
			return &fakeResp{payload: readDataPayload(b)}
		case ads.IGrpEcatSlaveStateMachine:
			if size != 4 {
				t.Errorf("state read size = %d, want 4", size)
			}
			b := make([]byte, 4)
			binary.LittleEndian.PutUint16(b[0:2], 4) // SAFEOP
			binary.LittleEndian.PutUint16(b[2:4], 8) // OP
			return &fakeResp{payload: readDataPayload(b)}
		}
		return &fakeResp{payload: failedReadPayload(ads.ErrInvalidGroup.Code)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	slaves, err := c.ReadECatSlaves()
	if err != nil {
		t.Fatalf("ReadECatSlaves: %v", err)
	}
	want := []ECatSlaveState{{StationAddress: 1001, State: 4}, {StationAddress: 1002, State: 8}}
	if len(slaves) != len(want) {
		t.Fatalf("len(slaves) = %d, want %d", len(slaves), len(want))
	}
	for i := range want {
		if slaves[i] != want[i] {
			t.Errorf("slaves[%d] = %+v, want %+v", i, slaves[i], want[i])
		}
	}
}

// TestReadECatSlavesShortStates: a truncated state table
// reports ErrInvalidData.
func TestReadECatSlavesShortStates(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpEcatCountSlave:
			cnt := make([]byte, 4)
			binary.LittleEndian.PutUint32(cnt, 2)
			return &fakeResp{payload: readDataPayload(cnt)}
		case ads.IGrpEcatSlaveAddresses:
			return &fakeResp{payload: readDataPayload(make([]byte, 4))}
		case ads.IGrpEcatSlaveStateMachine:
			return &fakeResp{payload: readDataPayload(make([]byte, 2))}
		}
		return &fakeResp{payload: failedReadPayload(ads.ErrInvalidGroup.Code)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.ReadECatSlaves(); !errors.Is(err, ads.ErrInvalidData) {
		t.Errorf("err = %v, want ErrInvalidData", err)
	}
}
