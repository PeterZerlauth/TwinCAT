package client_test

import (
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// ListDataTypes tests on the scripted fake router.

// dtTestEntries builds a struct and an enum type entry.
func dtTestEntries() []symbol.DataTypeEntry {
	return []symbol.DataTypeEntry{
		{
			Version: 1, Name: "ST_Person", TypeName: "ST_Person",
			Size: 8, BaseTypeId: 65,
			SubEntries: []symbol.DataTypeEntry{
				{Name: "age", TypeName: "DINT", Size: 4, BaseTypeId: symbol.DINT},
			},
		},
		{
			Version: 1, Name: "E_Range", TypeName: "E_Range",
			Size: 1, BaseTypeId: symbol.BYTE, Flags: symbol.DTFlagEnum,
			EnumValues: []symbol.DataTypeEnumValue{
				{Name: "low", Value: []byte{0}},
				{Name: "high", Value: []byte{1}},
			},
		},
	}
}

// dtInfoPayload builds a v3 upload info payload.
func dtInfoPayload(dtCount uint32, blob []byte) []byte {
	return ads.EncodeUploadInfoV3(5, 100, dtCount, uint32(len(blob)), 65001, 0)
}

func TestListDataTypesSingleRead(t *testing.T) {
	entries := dtTestEntries()
	blob := symbol.EncodeDataTypeEntries(entries)
	c := dtTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		group, _, size, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymUploadInfo2:
			return &fakeResp{payload: readDataPayload(dtInfoPayload(2, blob))}
		case ads.IGrpSymDTUpload:
			if size != uint32(len(blob)) {
				t.Errorf("blob read size = %d, want %d", size, len(blob))
			}
			return &fakeResp{payload: readDataPayload(blob)}
		}
		t.Errorf("unexpected group 0x%X", group)
		return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
	})
	got, err := c.ListDataTypes()
	if err != nil {
		t.Fatalf("ListDataTypes: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("entries = %d, want 2", len(got))
	}
	if got[0].Name != "ST_Person" || len(got[0].SubEntries) != 1 {
		t.Errorf("entry 0 = %+v", got[0])
	}
	if got[1].Name != "E_Range" || len(got[1].EnumValues) != 2 {
		t.Errorf("entry 1 = %+v", got[1])
	}
}

func TestListDataTypesLegacyFallback(t *testing.T) {
	// The fake rejects 0xF00F; the client must fall back
	// to the v1 0xF00C info and report no data types.
	c := dtTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		group, _, _, _ := parseReadReq(t, payload)
		if group == ads.IGrpSymUploadInfo2 {
			return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
		}
		if group == ads.IGrpSymUploadInfo {
			return &fakeResp{payload: readDataPayload([]byte{
				5, 0, 0, 0, 100, 0, 0, 0,
			})}
		}
		t.Errorf("unexpected group 0x%X", group)
		return &fakeResp{payload: rpcErrPayload(ads.ErrInvalidGroup.Code)}
	})
	got, err := c.ListDataTypes()
	if err != nil {
		t.Fatalf("ListDataTypes: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("entries = %d, want 0", len(got))
	}
}

func TestListDataTypesCountMismatch(t *testing.T) {
	entries := dtTestEntries()
	blob := symbol.EncodeDataTypeEntries(entries)
	c := dtTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		group, _, _, _ := parseReadReq(t, payload)
		if group == ads.IGrpSymUploadInfo2 {
			// Info claims three types; the blob has two.
			return &fakeResp{payload: readDataPayload(dtInfoPayload(3, blob))}
		}
		return &fakeResp{payload: readDataPayload(blob)}
	})
	if _, err := c.ListDataTypes(); err == nil {
		t.Fatal("count mismatch: no error")
	}
}

// dtTestClient connects a fake-routed client.
func dtTestClient(t *testing.T, handle func(ads.Header, []byte) *fakeResp) *client.Client {
	t.Helper()
	c := newFakeClient(t, time.Second, handle)
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return c
}
