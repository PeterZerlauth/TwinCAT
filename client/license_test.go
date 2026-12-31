package client

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// License tests on the fake router: the wire shapes
// mirror the C++ LicenseAccess groups.

// licenseInfoBlob hand-builds the 48-byte wire image of
// TcLicenseOnlineInfo.
func licenseInfoBlob(id [16]byte, expire int64,
	count, used, result, volumeNo uint32, ignored uint64) []byte {
	b := make([]byte, 48)
	copy(b[0:16], id[:])
	binary.LittleEndian.PutUint64(b[16:24], uint64(expire))
	binary.LittleEndian.PutUint32(b[24:28], count)
	binary.LittleEndian.PutUint32(b[28:32], used)
	binary.LittleEndian.PutUint32(b[32:36], result)
	binary.LittleEndian.PutUint32(b[36:40], volumeNo)
	binary.LittleEndian.PutUint64(b[40:48], ignored)
	return b
}

// TestLicensePlatformInfo covers the three platform-info
// reads (offsets 0x2, 0x1, 0x5).
func TestLicensePlatformInfo(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, offset, _, _ := parseReadReq(t, payload)
		if group != ads.IGrpLicensePlatformInfo {
			t.Errorf("read group = %#x, want %#x", group, ads.IGrpLicensePlatformInfo)
		}
		switch offset {
		case 2:
			b := make([]byte, 2)
			binary.LittleEndian.PutUint16(b, 0x1234)
			return &fakeResp{payload: readDataPayload(b)}
		case 1:
			b := make([]byte, 16)
			for i := range b {
				b[i] = byte(i + 1)
			}
			return &fakeResp{payload: readDataPayload(b)}
		case 5:
			b := make([]byte, 4)
			binary.LittleEndian.PutUint32(b, 77)
			return &fakeResp{payload: readDataPayload(b)}
		}
		return &fakeResp{payload: failedReadPayload(ads.ErrDeviceInvalidParam.Code)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	id, err := c.LicensePlatformID()
	if err != nil || id != 0x1234 {
		t.Errorf("LicensePlatformID = %#x, %v; want 0x1234", id, err)
	}
	sys, err := c.LicenseSystemID()
	if err != nil {
		t.Fatalf("LicenseSystemID: %v", err)
	}
	for i := range sys {
		if sys[i] != byte(i+1) {
			t.Errorf("system id byte %d = %d, want %d", i, sys[i], i+1)
		}
	}
	vol, err := c.LicenseVolumeNo()
	if err != nil || vol != 77 {
		t.Errorf("LicenseVolumeNo = %d, %v; want 77", vol, err)
	}
}

// TestLicensePlatformInfoShort: a short platform read
// reports ErrInvalidData.
func TestLicensePlatformInfoShort(t *testing.T) {
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		return &fakeResp{payload: readDataPayload(make([]byte, 1))}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.LicensePlatformID(); !errors.Is(err, ads.ErrInvalidData) {
		t.Errorf("err = %v, want ErrInvalidData", err)
	}
}

// TestLicenseOnlineInfoEmpty: a zero count ends the list
// without a second read.
func TestLicenseOnlineInfoEmpty(t *testing.T) {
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
	infos, err := c.LicenseOnlineInfo()
	if err != nil || infos != nil {
		t.Errorf("LicenseOnlineInfo = %+v, %v; want nil, nil", infos, err)
	}
	if reads != 1 {
		t.Errorf("reads = %d, want 1 (no record read for an empty list)", reads)
	}
}

// TestLicenseOnlineInfo decodes a two-record list.
func TestLicenseOnlineInfo(t *testing.T) {
	var id1, id2 [16]byte
	id1[0] = 0xAA
	id2[0] = 0xBB
	blob := licenseInfoBlob(id1, 12345, 10, 4, 0, 9, 0)
	blob = append(blob, licenseInfoBlob(id2, 67890, 0, 0, 515, 8, 0)...)
	var reads int
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		reads++
		group, offset, size, _ := parseReadReq(t, payload)
		if group != ads.IGrpLicenseList || offset != 0 {
			t.Errorf("read = group %#x offset %d, want group %#x offset 0",
				group, offset, ads.IGrpLicenseList)
		}
		if reads == 1 {
			cnt := make([]byte, 4)
			binary.LittleEndian.PutUint32(cnt, 2)
			return &fakeResp{payload: readDataPayload(cnt)}
		}
		if size != 96 {
			t.Errorf("record read size = %d, want 96", size)
		}
		return &fakeResp{payload: readDataPayload(blob)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	infos, err := c.LicenseOnlineInfo()
	if err != nil {
		t.Fatalf("LicenseOnlineInfo: %v", err)
	}
	if len(infos) != 2 {
		t.Fatalf("len(infos) = %d, want 2", len(infos))
	}
	if infos[0].LicenseId != id1 || infos[1].LicenseId != id2 {
		t.Errorf("license ids = %x / %x, want %x / %x",
			infos[0].LicenseId, infos[1].LicenseId, id1, id2)
	}
	if infos[0].ExpireTime != 12345 || infos[0].Count != 10 ||
		infos[0].Used != 4 || infos[0].Result != 0 || infos[0].VolumeNo != 9 {
		t.Errorf("info[0] = %+v", infos[0])
	}
	if infos[1].ExpireTime != 67890 || infos[1].Result != 515 || infos[1].VolumeNo != 8 {
		t.Errorf("info[1] = %+v", infos[1])
	}
}

// TestLicenseOnlineInfoHugeCount: an absurd record count
// is rejected before a second read goes out.
func TestLicenseOnlineInfoHugeCount(t *testing.T) {
	var reads int
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		reads++
		cnt := make([]byte, 4)
		binary.LittleEndian.PutUint32(cnt, 0x10000000)
		return &fakeResp{payload: readDataPayload(cnt)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := c.LicenseOnlineInfo(); !errors.Is(err, ads.ErrInvalidData) {
		t.Errorf("err = %v, want ErrInvalidData", err)
	}
	if reads != 1 {
		t.Errorf("reads = %d, want 1 (no record read after the guard)", reads)
	}
}

// TestLicenseText checks the name and order-number reads:
// the license ID rides as write data, the answer is
// NUL-terminated.
func TestLicenseText(t *testing.T) {
	var id [16]byte
	id[0] = 0xAA
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdReadWrite {
			return nil
		}
		group, offset, readSize, writeSize, writeData := parseReadWriteReq(t, payload)
		if offset != 0 || writeSize != 16 || len(writeData) != 16 {
			t.Errorf("rw req = offset %d write %d bytes, want offset 0 write 16", offset, writeSize)
		}
		for i := range id {
			if writeData[i] != id[i] {
				t.Fatalf("write data byte %d = %d, want %d", i, writeData[i], id[i])
			}
		}
		switch group {
		case ads.IGrpLicenseName:
			if readSize != 64 {
				t.Errorf("name read size = %d, want 64", readSize)
			}
			answer := append([]byte("TF6100 TC3 ADS"), 0)
			return &fakeResp{payload: rwDataPayload(0, answer)}
		case ads.IGrpLicenseOrderNo:
			if readSize != 16 {
				t.Errorf("order-no read size = %d, want 16", readSize)
			}
			return &fakeResp{payload: rwDataPayload(0, []byte("KF6100"))}
		}
		return &fakeResp{payload: rwDataPayload(ads.ErrInvalidGroup.Code, nil)}
	})
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	name, err := c.LicenseName(id)
	if err != nil || name != "TF6100 TC3 ADS" {
		t.Errorf("LicenseName = %q, %v; want %q", name, err, "TF6100 TC3 ADS")
	}
	order, err := c.LicenseOrderNo(id)
	if err != nil || order != "KF6100" {
		t.Errorf("LicenseOrderNo = %q, %v; want %q", order, err, "KF6100")
	}
}

// TestNulString pins the NUL-termination decode.
func TestNulString(t *testing.T) {
	if got := nulString([]byte("abc\x00xyz")); got != "abc" {
		t.Errorf("nulString = %q, want %q", got, "abc")
	}
	if got := nulString([]byte("abc")); got != "abc" {
		t.Errorf("nulString unterminated = %q, want %q", got, "abc")
	}
	if got := nulString(nil); got != "" {
		t.Errorf("nulString(nil) = %q, want %q", got, "")
	}
}
