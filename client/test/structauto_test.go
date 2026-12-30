package client_test

import (
	"bytes"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// ReadStructAuto/WriteStructAuto tests: the registry's
// wire offsets drive the decode, no field spec needed.

// autoTestEntries builds the test registry: ST_Auto (flat
// struct), ST_Oouter (nested struct, array, enum member),
// the array type and the enum type.
func autoTestEntries() []symbol.DataTypeEntry {
	return []symbol.DataTypeEntry{
		{
			Version: 1, Name: "ST_Auto", TypeName: "ST_Auto",
			Size: 20, BaseTypeId: symbol.BIGTYPE,
			SubEntries: []symbol.DataTypeEntry{
				{Name: "Counter", TypeName: "DINT", Size: 4, BaseTypeId: symbol.DINT, Offset: 0},
				{Name: "Flag", TypeName: "BOOL", Size: 1, BaseTypeId: symbol.BOOL, Offset: 4},
				{Name: "Scale", TypeName: "REAL", Size: 4, BaseTypeId: symbol.REAL, Offset: 8},
				{Name: "Name", TypeName: "STRING", Size: 6, BaseTypeId: symbol.STRING, Offset: 12},
			},
		},
		{
			Version: 1, Name: "ST_Oouter", TypeName: "ST_Oouter",
			Size: 40, BaseTypeId: symbol.BIGTYPE,
			SubEntries: []symbol.DataTypeEntry{
				{Name: "Inner", TypeName: "ST_Auto", Size: 20, BaseTypeId: symbol.BIGTYPE, Offset: 0},
				{Name: "Code", TypeName: "DINT", Size: 4, BaseTypeId: symbol.DINT, Offset: 20},
				{Name: "Vals", TypeName: "ARRAY [0..2] OF DINT", Size: 12, BaseTypeId: symbol.DINT, Offset: 24,
					ArrayDim: []symbol.DataTypeArrayDim{{LowerBound: 0, Elements: 3}}},
				{Name: "Level", TypeName: "E_Level", Size: 1, BaseTypeId: symbol.BYTE, Offset: 36,
					Flags: symbol.DTFlagEnum},
			},
		},
		{
			Version: 1, Name: "ARRAY [0..2] OF DINT", TypeName: "ARRAY [0..2] OF DINT",
			Size: 12, BaseTypeId: symbol.DINT,
			ArrayDim: []symbol.DataTypeArrayDim{{LowerBound: 0, Elements: 3}},
		},
		{
			Version: 1, Name: "E_Level", TypeName: "E_Level",
			Size: 1, BaseTypeId: symbol.BYTE, Flags: symbol.DTFlagEnum,
			EnumValues: []symbol.DataTypeEnumValue{
				{Name: "low", Value: []byte{0}},
				{Name: "run", Value: []byte{1}},
			},
		},
	}
}

// autoTestImage is the ST_Oouter image: Inner = ST_Auto
// (7, true, 2.5, "hi"), Code 99, Vals [1 2 3], Level 2.
var autoTestImage = []byte{
	7, 0, 0, 0, // Counter
	1,       // Flag
	0, 0, 0, // pad
	0x00, 0x00, 0x20, 0x40, // Scale 2.5
	'h', 'i', 0, 0, 0, 0, // Name
	0, 0, // pad
	99, 0, 0, 0, // Code
	1, 0, 0, 0, 2, 0, 0, 0, 3, 0, 0, 0, // Vals
	2,       // Level
	0, 0, 0, // pad
}

// autoSymBlob is MAIN.auto's symbol info: type ST_Oouter.
func autoSymBlob() []byte {
	return symEntryBlob("MAIN.auto", "ST_Oouter", 2, 40, symbol.BIGTYPE)
}

// autoMember returns a decoded member's value by name.
func autoMember(t *testing.T, members []client.StructMember, name string) any {
	t.Helper()
	for _, m := range members {
		if m.Name == name {
			return m.Value
		}
	}
	t.Fatalf("member %q not decoded", name)
	return nil
}

func TestReadStructAuto(t *testing.T) {
	entries := autoTestEntries()
	blob := symbol.EncodeDataTypeEntries(entries)
	c := dtTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, offset, size, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(autoSymBlob())}
		case ads.IGrpSymUploadInfo2:
			return &fakeResp{payload: readDataPayload(dtInfoPayload(uint32(len(entries)), blob))}
		case ads.IGrpSymDTUpload:
			return &fakeResp{payload: readDataPayload(blob)}
		case ads.IGrpSymValByHnd:
			if offset != 2 || size != 40 {
				t.Errorf("value read = offset %d size %d, want 2/40", offset, size)
			}
			return &fakeResp{payload: readDataPayload(autoTestImage)}
		}
		return nil
	})

	got, err := c.ReadStructAuto("MAIN.auto")
	if err != nil {
		t.Fatalf("ReadStructAuto: %v", err)
	}
	if len(got) != 4 {
		t.Fatalf("members = %d, want 4", len(got))
	}
	inner, ok := autoMember(t, got, "Inner").([]client.StructMember)
	if !ok {
		t.Fatalf("Inner = %T, want []client.StructMember", autoMember(t, got, "Inner"))
	}
	if len(inner) != 4 ||
		inner[0].Name != "Counter" || inner[0].Value != int32(7) ||
		inner[1].Name != "Flag" || inner[1].Value != true ||
		inner[2].Name != "Scale" || inner[2].Value != float32(2.5) ||
		inner[3].Name != "Name" || inner[3].Value != "hi" {
		t.Errorf("Inner = %+v, want [7 true 2.5 hi]", inner)
	}
	if v := autoMember(t, got, "Code"); v != int32(99) {
		t.Errorf("Code = %v (%T), want int32(99)", v, v)
	}
	vals, ok := autoMember(t, got, "Vals").([]any)
	if !ok || len(vals) != 3 || vals[0] != int32(1) || vals[1] != int32(2) || vals[2] != int32(3) {
		t.Errorf("Vals = %v, want [1 2 3]", autoMember(t, got, "Vals"))
	}
	if v := autoMember(t, got, "Level"); v != uint8(2) {
		t.Errorf("Level = %v (%T), want uint8(2)", v, v)
	}
}

func TestWriteStructAuto(t *testing.T) {
	entries := autoTestEntries()
	blob := symbol.EncodeDataTypeEntries(entries)
	var written []byte
	var writeHits int32
	c := dtTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(autoSymBlob())}
			case ads.IGrpSymUploadInfo2:
				return &fakeResp{payload: readDataPayload(dtInfoPayload(uint32(len(entries)), blob))}
			case ads.IGrpSymDTUpload:
				return &fakeResp{payload: readDataPayload(blob)}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 2 {
				t.Errorf("write = group %#x offset %d, want 0xF005 offset 2", group, offset)
				return &fakeResp{payload: writeErrPayload(ads.ErrDeviceError.Code)}
			}
			atomic.AddInt32(&writeHits, 1)
			written = append([]byte(nil), data...)
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	err := c.WriteStructAuto("MAIN.auto", []client.StructMember{
		{Name: "Inner", Value: []client.StructMember{
			{Name: "Counter", Value: int32(8)},
			{Name: "Flag", Value: false},
			{Name: "Scale", Value: float32(1)},
			{Name: "Name", Value: "yo"},
		}},
		{Name: "Code", Value: int32(7)},
		{Name: "Vals", Value: []any{int32(4), int32(5), int32(6)}},
		{Name: "Level", Value: uint8(1)},
	})
	if err != nil {
		t.Fatalf("WriteStructAuto: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Fatalf("write hits = %d, want 1", writeHits)
	}
	want := []byte{
		8, 0, 0, 0, 0, 0, 0, 0,
		0x00, 0x00, 0x80, 0x3F,
		'y', 'o', 0, 0, 0, 0,
		0, 0,
		7, 0, 0, 0,
		4, 0, 0, 0, 5, 0, 0, 0, 6, 0, 0, 0,
		1, 0, 0, 0,
	}
	if !bytes.Equal(written, want) {
		t.Errorf("written = %x, want %x", written, want)
	}
}

func TestWriteStructAutoPartial(t *testing.T) {
	// Members left out keep their zero image.
	entries := autoTestEntries()
	blob := symbol.EncodeDataTypeEntries(entries)
	var written []byte
	c := dtTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(autoSymBlob())}
			case ads.IGrpSymUploadInfo2:
				return &fakeResp{payload: readDataPayload(dtInfoPayload(uint32(len(entries)), blob))}
			case ads.IGrpSymDTUpload:
				return &fakeResp{payload: readDataPayload(blob)}
			}
		case ads.CmdWrite:
			_, _, _, data := parseReadReq(t, payload)
			written = append([]byte(nil), data...)
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	err := c.WriteStructAuto("MAIN.auto", []client.StructMember{
		{Name: "Code", Value: int32(7)},
	})
	if err != nil {
		t.Fatalf("WriteStructAuto: %v", err)
	}
	want := make([]byte, 40)
	want[20], want[21] = 7, 0
	if !bytes.Equal(written, want) {
		t.Errorf("written = %x, want only Code set", written)
	}
}

func TestReadStructAutoErrors(t *testing.T) {
	entries := autoTestEntries()
	blob := symbol.EncodeDataTypeEntries(entries)

	// A symbol whose type is not in the registry fails.
	missing := dtTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(
				symEntryBlob("MAIN.auto", "ST_Missing", 2, 40, symbol.BIGTYPE))}
		case ads.IGrpSymUploadInfo2:
			return &fakeResp{payload: readDataPayload(dtInfoPayload(uint32(len(entries)), blob))}
		case ads.IGrpSymDTUpload:
			return &fakeResp{payload: readDataPayload(blob)}
		case ads.IGrpSymValByHnd:
			return &fakeResp{payload: readDataPayload(autoTestImage)}
		}
		return nil
	})
	_, err := missing.ReadStructAuto("MAIN.auto")
	if err == nil || !strings.Contains(err.Error(), "registry") {
		t.Errorf("error = %v, want the registry complaint", err)
	}

	// A non-BIGTYPE symbol fails before the registry read.
	scalar := dtTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(
				symEntryBlob("MAIN.n", "DINT", 2, 4, symbol.DINT))}
		}
		return nil
	})
	if _, err := scalar.ReadStructAuto("MAIN.n"); err == nil {
		t.Error("ReadStructAuto on a DINT symbol should fail")
	}

	// A member offset past the image fails the decode.
	bad := dtTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(
				symEntryBlob("MAIN.auto", "ST_Auto", 2, 20, symbol.BIGTYPE))}
		case ads.IGrpSymUploadInfo2:
			return &fakeResp{payload: readDataPayload(
				dtInfoPayload(1, symbol.EncodeDataTypeEntries([]symbol.DataTypeEntry{
					{
						Version: 1, Name: "ST_Auto", TypeName: "ST_Auto",
						Size: 20, BaseTypeId: symbol.BIGTYPE,
						SubEntries: []symbol.DataTypeEntry{
							{Name: "Counter", TypeName: "DINT", Size: 4, BaseTypeId: symbol.DINT, Offset: 100},
						},
					},
				})))}
		case ads.IGrpSymDTUpload:
			return &fakeResp{payload: readDataPayload(
				symbol.EncodeDataTypeEntries([]symbol.DataTypeEntry{
					{
						Version: 1, Name: "ST_Auto", TypeName: "ST_Auto",
						Size: 20, BaseTypeId: symbol.BIGTYPE,
						SubEntries: []symbol.DataTypeEntry{
							{Name: "Counter", TypeName: "DINT", Size: 4, BaseTypeId: symbol.DINT, Offset: 100},
						},
					},
				}))}
		case ads.IGrpSymValByHnd:
			return &fakeResp{payload: readDataPayload(make([]byte, 20))}
		}
		return nil
	})
	if _, err := bad.ReadStructAuto("MAIN.auto"); err == nil ||
		!strings.Contains(err.Error(), "exceeds") {
		t.Errorf("error = %v, want the image-bounds complaint", err)
	}
}

func TestWriteStructAutoErrors(t *testing.T) {
	entries := autoTestEntries()
	blob := symbol.EncodeDataTypeEntries(entries)
	c := dtTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(autoSymBlob())}
		case ads.IGrpSymUploadInfo2:
			return &fakeResp{payload: readDataPayload(dtInfoPayload(uint32(len(entries)), blob))}
		case ads.IGrpSymDTUpload:
			return &fakeResp{payload: readDataPayload(blob)}
		}
		return nil
	})

	// An unknown member name fails.
	err := c.WriteStructAuto("MAIN.auto", []client.StructMember{
		{Name: "Nope", Value: int32(1)},
	})
	if err == nil || !strings.Contains(err.Error(), "not in type") {
		t.Errorf("error = %v, want the unknown-member complaint", err)
	}
	// A wrong value type fails.
	err = c.WriteStructAuto("MAIN.auto", []client.StructMember{
		{Name: "Code", Value: "not a number"},
	})
	if err == nil {
		t.Error("WriteStructAuto with a bad value should fail")
	}
	// A nested member needing []StructMember rejects others.
	err = c.WriteStructAuto("MAIN.auto", []client.StructMember{
		{Name: "Inner", Value: 42},
	})
	if err == nil || !strings.Contains(err.Error(), "StructMember") {
		t.Errorf("error = %v, want the nested-struct complaint", err)
	}
}
