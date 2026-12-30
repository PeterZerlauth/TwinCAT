package symbol_test

import (
	"bytes"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// sampleStructType builds a struct entry with three fields.
func sampleStructType() symbol.DataTypeEntry {
	return symbol.DataTypeEntry{
		Version:    1,
		Name:       "ST_Person",
		TypeName:   "ST_Person",
		Comment:    "a person",
		Size:       12,
		BaseTypeId: 65, // ANY: struct base
		SubEntries: []symbol.DataTypeEntry{
			{Name: "age", TypeName: "DINT", Size: 4, BaseTypeId: symbol.DINT},
			{Name: "id", TypeName: "DWORD", Size: 4, BaseTypeId: symbol.DWORD},
			{Name: "name", TypeName: "STRING", Size: 4, BaseTypeId: symbol.STRING},
		},
	}
}

// sampleEnumType builds an enum entry with two values.
func sampleEnumType() symbol.DataTypeEntry {
	return symbol.DataTypeEntry{
		Version:    1,
		Name:       "E_Range",
		TypeName:   "E_Range",
		Size:       1,
		BaseTypeId: symbol.BYTE,
		Flags:      symbol.DTFlagEnum,
		EnumValues: []symbol.DataTypeEnumValue{
			{Name: "low", Value: []byte{0}},
			{Name: "high", Value: []byte{1}},
		},
	}
}

// sampleArrayType builds an array entry with one dimension.
func sampleArrayType() symbol.DataTypeEntry {
	return symbol.DataTypeEntry{
		Version:    1,
		Name:       "ARRAY [0..3] OF DINT",
		TypeName:   "ARRAY [0..3] OF DINT",
		Size:       16,
		BaseTypeId: symbol.DINT,
		ArrayDim:   []symbol.DataTypeArrayDim{{LowerBound: 0, Elements: 4}},
	}
}

func TestDataTypeEntryRoundTrip(t *testing.T) {
	in := []symbol.DataTypeEntry{sampleStructType(), sampleEnumType(), sampleArrayType()}
	blob := symbol.EncodeDataTypeEntries(in)
	out, err := symbol.ParseDataTypeEntries(blob)
	if err != nil {
		t.Fatalf("ParseDataTypeEntries: %v", err)
	}
	if len(out) != len(in) {
		t.Fatalf("entries = %d, want %d", len(out), len(in))
	}
	for i := range in {
		got, want := out[i], in[i]
		if got.Name != want.Name || got.TypeName != want.TypeName {
			t.Errorf("entry %d: %q/%q, want %q/%q",
				i, got.Name, got.TypeName, want.Name, want.TypeName)
		}
		if got.Comment != want.Comment {
			t.Errorf("entry %d: comment %q", i, got.Comment)
		}
		if got.Size != want.Size || got.BaseTypeId != want.BaseTypeId {
			t.Errorf("entry %d: size/base mismatch", i)
		}
		if got.EntryLength != uint32(symbol.DataTypeEntrySize(want)) {
			t.Errorf("entry %d: entryLength %d", i, got.EntryLength)
		}
		if len(got.SubEntries) != len(want.SubEntries) {
			t.Fatalf("entry %d: subEntries %d, want %d",
				i, len(got.SubEntries), len(want.SubEntries))
		}
		for j := range want.SubEntries {
			gs, ws := got.SubEntries[j], want.SubEntries[j]
			if gs.Name != ws.Name || gs.TypeName != ws.TypeName ||
				gs.Size != ws.Size || gs.BaseTypeId != ws.BaseTypeId {
				t.Errorf("entry %d sub %d: %q/%q ≠ %q/%q",
					i, j, gs.Name, gs.TypeName, ws.Name, ws.TypeName)
			}
		}
		if len(got.ArrayDim) != len(want.ArrayDim) {
			t.Fatalf("entry %d: arrayDim %d", i, len(got.ArrayDim))
		}
		for j := range want.ArrayDim {
			if got.ArrayDim[j] != want.ArrayDim[j] {
				t.Errorf("entry %d dim %d: %+v", i, j, got.ArrayDim[j])
			}
		}
		if len(got.EnumValues) != len(want.EnumValues) {
			t.Fatalf("entry %d: enumValues %d", i, len(got.EnumValues))
		}
		for j := range want.EnumValues {
			gv, wv := got.EnumValues[j], want.EnumValues[j]
			if gv.Name != wv.Name || !bytes.Equal(gv.Value, wv.Value) {
				t.Errorf("entry %d enum %d: %q %v", i, j, gv.Name, gv.Value)
			}
		}
	}
}

func TestDataTypeEntryAttributes(t *testing.T) {
	e := sampleStructType()
	e.Flags |= symbol.DTFlagAttributes
	e.Attributes = []symbol.DataTypeAttribute{
		{Name: "PouType", Value: "DUT"},
		{Name: "displayMaxValue", Value: ""},
	}
	blob := symbol.EncodeDataTypeEntry(e)
	out, err := symbol.ParseDataTypeEntries(blob)
	if err != nil {
		t.Fatalf("ParseDataTypeEntries: %v", err)
	}
	if len(out) != 1 || len(out[0].Attributes) != 2 {
		t.Fatalf("attributes = %+v", out)
	}
	if out[0].Attributes[0].Name != "PouType" ||
		out[0].Attributes[0].Value != "DUT" {
		t.Errorf("attr 0 = %+v", out[0].Attributes[0])
	}
	if out[0].Attributes[1].Value != "" {
		t.Errorf("attr 1 value = %q, want empty", out[0].Attributes[1].Value)
	}
}

// TestDataTypeEntryGUIDAndAttributes is a regression test for
// the section-walk bug: a GUID section followed by an
// attributes section must each be consumed exactly once. The
// old loop re-walked the flag bits and over-consumed the
// entry ("sections end at N, entry length M").
func TestDataTypeEntryGUIDAndAttributes(t *testing.T) {
	e := sampleStructType()
	e.Flags |= symbol.DTFlagGUID | symbol.DTFlagAttributes
	e.Attributes = []symbol.DataTypeAttribute{
		{Name: "PouType", Value: "DUT"},
		{Name: "TcContextName", Value: "PlcTask"},
	}
	blob := symbol.EncodeDataTypeEntry(e)
	out, err := symbol.ParseDataTypeEntries(blob)
	if err != nil {
		t.Fatalf("ParseDataTypeEntries: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("entries = %d, want 1", len(out))
	}
	if out[0].Flags&symbol.DTFlagGUID == 0 {
		t.Errorf("GUID flag lost: flags = %#x", out[0].Flags)
	}
	if len(out[0].Attributes) != 2 {
		t.Fatalf("attributes = %+v, want 2", out[0].Attributes)
	}
	if out[0].Attributes[0].Name != "PouType" ||
		out[0].Attributes[0].Value != "DUT" {
		t.Errorf("attr 0 = %+v", out[0].Attributes[0])
	}
	if out[0].Attributes[1].Name != "TcContextName" ||
		out[0].Attributes[1].Value != "PlcTask" {
		t.Errorf("attr 1 = %+v", out[0].Attributes[1])
	}
	if len(out[0].SubEntries) != 3 {
		t.Errorf("subEntries = %d, want 3", len(out[0].SubEntries))
	}
}

func TestDataTypeEntryNestedSubEntries(t *testing.T) {
	inner := symbol.DataTypeEntry{
		Name: "inner", TypeName: "ST_Inner", Size: 4,
		BaseTypeId: 65,
		SubEntries: []symbol.DataTypeEntry{
			{Name: "x", TypeName: "BYTE", Size: 1, BaseTypeId: symbol.BYTE},
		},
	}
	outer := symbol.DataTypeEntry{
		Name: "outer", TypeName: "ST_Outer", Size: 8,
		BaseTypeId: 65,
		SubEntries: []symbol.DataTypeEntry{inner},
	}
	blob := symbol.EncodeDataTypeEntry(outer)
	out, err := symbol.ParseDataTypeEntries(blob)
	if err != nil {
		t.Fatalf("ParseDataTypeEntries: %v", err)
	}
	if len(out) != 1 || len(out[0].SubEntries) != 1 ||
		len(out[0].SubEntries[0].SubEntries) != 1 {
		t.Fatalf("nested parse = %+v", out)
	}
	if out[0].SubEntries[0].SubEntries[0].Name != "x" {
		t.Errorf("deep field = %q", out[0].SubEntries[0].SubEntries[0].Name)
	}
}

func TestParseDataTypeEntriesTruncated(t *testing.T) {
	blob := symbol.EncodeDataTypeEntry(sampleStructType())
	for _, n := range []int{1, 41, 44, len(blob) - 1} {
		if _, err := symbol.ParseDataTypeEntries(blob[:n]); err == nil {
			t.Errorf("truncated to %d bytes: no error", n)
		}
	}
}

func TestParseDataTypeEntriesBadLength(t *testing.T) {
	blob := symbol.EncodeDataTypeEntry(sampleStructType())
	// entryLength beyond the blob.
	bad := append([]byte(nil), blob...)
	bad[0] = 0xFF
	bad[1] = 0xFF
	bad[2] = 0xFF
	bad[3] = 0x7F
	if _, err := symbol.ParseDataTypeEntries(bad); err == nil {
		t.Fatal("oversized entryLength: no error")
	}
	// entryLength below the minimum.
	bad[0] = 10
	if _, err := symbol.ParseDataTypeEntries(bad); err == nil {
		t.Fatal("undersized entryLength: no error")
	}
}

func TestParseDataTypeEntriesMissingNUL(t *testing.T) {
	e := sampleStructType()
	blob := symbol.EncodeDataTypeEntry(e)
	// The entry-name bytes start at offset 42 (the u16
	// lengths live in the header); the NUL follows them.
	nulOff := 42 + len(e.Name)
	blob[nulOff] = 'X'
	if _, err := symbol.ParseDataTypeEntries(blob); err == nil {
		t.Fatal("missing NUL: no error")
	}
}

func TestParseDataTypeEntriesEmpty(t *testing.T) {
	out, err := symbol.ParseDataTypeEntries(nil)
	if err != nil || len(out) != 0 {
		t.Fatalf("empty blob: %v %+v", err, out)
	}
}

func TestParseUploadInfoVersions(t *testing.T) {
	v1 := ads.EncodeUploadInfoV3(7, 111, 2, 222, 65001, 3)
	info, err := ads.ParseUploadInfo(v1[:8])
	if err != nil {
		t.Fatalf("v1: %v", err)
	}
	if info.Version != ads.UploadInfoV1 || info.SymbolCount != 7 ||
		info.SymbolsBlockSize != 111 {
		t.Errorf("v1 = %+v", info)
	}
	info, err = ads.ParseUploadInfo(v1[:24])
	if err != nil {
		t.Fatalf("v2: %v", err)
	}
	if info.Version != ads.UploadInfoV2 || info.DataTypeCount != 2 ||
		info.DataTypesBlobSize != 222 {
		t.Errorf("v2 = %+v", info)
	}
	info, err = ads.ParseUploadInfo(v1)
	if err != nil {
		t.Fatalf("v3: %v", err)
	}
	if info.Version != ads.UploadInfoV3 || info.EncodingCodePage != 65001 ||
		info.Flags != 3 {
		t.Errorf("v3 = %+v", info)
	}
	if _, err := ads.ParseUploadInfo([]byte{1, 2, 3}); err == nil {
		t.Fatal("short payload: no error")
	}
}
