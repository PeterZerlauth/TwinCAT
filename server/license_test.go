package server

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// The license index groups are a stub: they answer cleanly
// but serve only zeroed/empty data (no license view). The
// tests below pin that contract.

// TestLicensePlatformIdStub checks the platform-ID field
// (group 0x01010004, offset 0x2) reads back as zero.
func TestLicensePlatformIdStub(t *testing.T) {
	s := testServer(t)
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpLicensePlatformInfo, 0x2, 2))
	data := readData(t, resp)
	if !bytes.Equal(data, []byte{0, 0}) {
		t.Errorf("platformId = % X, want zero", data)
	}
}

// TestLicenseSystemIdStub checks the system-ID GUID field
// (offset 0x1) reads back as 16 zero bytes.
func TestLicenseSystemIdStub(t *testing.T) {
	s := testServer(t)
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpLicensePlatformInfo, 0x1, 16))
	data := readData(t, resp)
	if len(data) != 16 {
		t.Fatalf("len = %d, want 16", len(data))
	}
	for i, b := range data {
		if b != 0 {
			t.Fatalf("systemId[%d] = % X, want zero", i, data)
		}
	}
}

// TestLicenseVolumeNoStub checks the volume-number field
// (offset 0x5) reads back as zero.
func TestLicenseVolumeNoStub(t *testing.T) {
	s := testServer(t)
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpLicensePlatformInfo, 0x5, 4))
	data := readData(t, resp)
	if !bytes.Equal(data, []byte{0, 0, 0, 0}) {
		t.Errorf("volumeNo = % X, want zero", data)
	}
}

// TestLicensePlatformBadOffset rejects an unknown platform
// offset with ErrDeviceInvalidParam.
func TestLicensePlatformBadOffset(t *testing.T) {
	s := testServer(t)
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpLicensePlatformInfo, 0x9, 4))
	if code := u32At(resp, 0); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("code = 0x%04X, want 0x%04X", code, ads.ErrDeviceInvalidParam.Code)
	}
}

// TestLicenseListCountStub checks the license-count read
// (group 0x01010006, size 4) reports zero licenses.
func TestLicenseListCountStub(t *testing.T) {
	s := testServer(t)
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpLicenseList, 0, 4))
	data := readData(t, resp)
	if !bytes.Equal(data, []byte{0, 0, 0, 0}) {
		t.Errorf("count = % X, want zero", data)
	}
}

// TestLicenseListBadSize rejects a size other than the
// 4-byte count; the stub serves no license blob.
func TestLicenseListBadSize(t *testing.T) {
	s := testServer(t)
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpLicenseList, 0, 7))
	if code := u32At(resp, 0); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("code = 0x%04X, want 0x%04X", code, ads.ErrDeviceInvalidParam.Code)
	}
}

// TestLicenseNameStub reads back empty for any license
// ID; the client prints N/A then.
func TestLicenseNameStub(t *testing.T) {
	s := testServer(t)
	id := make([]byte, 16)
	id[0] = 1
	_, resp := call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpLicenseName, 0, 64, id...))
	data := readData(t, resp)
	if len(data) != 0 {
		t.Errorf("data = % X, want empty", data)
	}
}

// TestLicenseOrderNoStub reads back empty for any ID.
func TestLicenseOrderNoStub(t *testing.T) {
	s := testServer(t)
	id := make([]byte, 16)
	id[0] = 2
	_, resp := call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpLicenseOrderNo, 0, 16, id...))
	data := readData(t, resp)
	if len(data) != 0 {
		t.Errorf("data = % X, want empty", data)
	}
}

// TestLicenseNameBadIdSize rejects write data that is not
// exactly 16 bytes.
func TestLicenseNameBadIdSize(t *testing.T) {
	s := testServer(t)
	_, resp := call(t, s, ads.CmdReadWrite, rwPayload(ads.IGrpLicenseName, 0, 64, 1, 2, 3))
	if code := u32At(resp, 0); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("code = 0x%04X, want 0x%04X", code, ads.ErrDeviceInvalidParam.Code)
	}
}
