package server

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// dataTypeTestServer adds a struct and an enum type.
func dataTypeTestServer(t *testing.T) *Server {
	t.Helper()
	s := testServer(t)
	st := symbol.DataTypeEntry{
		Name:       "ST_Person",
		TypeName:   "ST_Person",
		Size:       12,
		BaseTypeId: 65, // ANY: struct base
		SubEntries: []symbol.DataTypeEntry{
			{Name: "age", TypeName: "DINT", Size: 4, BaseTypeId: symbol.DINT},
			{Name: "id", TypeName: "DWORD", Size: 4, BaseTypeId: symbol.DWORD},
			{Name: "name", TypeName: "STRING", Size: 4, BaseTypeId: symbol.STRING},
		},
	}
	en := symbol.DataTypeEntry{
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
	if err := s.AddDataType(st); err != nil {
		t.Fatalf("AddDataType ST_Person: %v", err)
	}
	if err := s.AddDataType(en); err != nil {
		t.Fatalf("AddDataType E_Range: %v", err)
	}
	return s
}

func TestUploadInfo2V3(t *testing.T) {
	s := dataTypeTestServer(t)
	_, resp := call(t, s, ads.CmdRead,
		readPayload(ads.IGrpSymUploadInfo2, 0, 64))
	data := rpcRespData(t, resp)
	if len(data) != 64 {
		t.Fatalf("info length = %d, want 64", len(data))
	}
	symCount, symSize := s.Table().UploadInfo()
	dtCount, dtSize := s.Table().TypesInfo()
	if got := u32At(data, 0); got != symCount {
		t.Errorf("symbolCount = %d, want %d", got, symCount)
	}
	if got := u32At(data, 4); got != symSize {
		t.Errorf("symbolsBlockSize = %d, want %d", got, symSize)
	}
	if got := u32At(data, 8); got != dtCount {
		t.Errorf("dataTypeCount = %d, want %d", got, dtCount)
	}
	if got := u32At(data, 12); got != dtSize {
		t.Errorf("dataTypesBlockSize = %d, want %d", got, dtSize)
	}
	if got := u32At(data, 32); got != utf8CodePage {
		t.Errorf("encodingCodePage = %d, want %d", got, utf8CodePage)
	}
	// Dynamic counts and reserved area stay zero.
	for _, off := range []int{16, 20, 24, 28, 40, 44, 48, 52, 56, 60} {
		if got := u32At(data, off); got != 0 {
			t.Errorf("reserved u32 @%d = %d, want 0", off, got)
		}
	}
}

func TestUploadInfo2ShortRead(t *testing.T) {
	s := testServer(t)
	_, resp := call(t, s, ads.CmdRead,
		readPayload(ads.IGrpSymUploadInfo2, 0, 63))
	if code := rpcResult(t, resp); code != ads.ErrInvalidSize.Code {
		t.Errorf("result = 0x%X, want 0x%X (ErrInvalidSize)",
			code, ads.ErrInvalidSize.Code)
	}
}

func TestDataTypeUploadBlob(t *testing.T) {
	s := dataTypeTestServer(t)
	_, _, dtCount, dtSize := s.Table().UploadInfo2()
	if dtCount != 2 {
		t.Fatalf("dataTypeCount = %d, want 2", dtCount)
	}
	_, resp := call(t, s, ads.CmdRead,
		readPayload(ads.IGrpSymDTUpload, 0, dtSize))
	data := rpcRespData(t, resp)
	if uint32(len(data)) != dtSize {
		t.Fatalf("blob length = %d, want %d", len(data), dtSize)
	}
	entries, err := symbol.ParseDataTypeEntries(data)
	if err != nil {
		t.Fatalf("ParseDataTypeEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	st := entries[0]
	if st.Name != "ST_Person" || st.TypeName != "ST_Person" {
		t.Errorf("ST entry = %q/%q", st.Name, st.TypeName)
	}
	if len(st.SubEntries) != 3 {
		t.Fatalf("ST subEntries = %d, want 3", len(st.SubEntries))
	}
	if st.SubEntries[0].Name != "age" || st.SubEntries[0].TypeName != "DINT" {
		t.Errorf("field 0 = %q/%q", st.SubEntries[0].Name, st.SubEntries[0].TypeName)
	}
	en := entries[1]
	if en.Name != "E_Range" {
		t.Errorf("enum entry = %q", en.Name)
	}
	if len(en.EnumValues) != 2 {
		t.Fatalf("enumValues = %d, want 2", len(en.EnumValues))
	}
	if en.EnumValues[1].Name != "high" || en.EnumValues[1].Value[0] != 1 {
		t.Errorf("enum value 1 = %q %v", en.EnumValues[1].Name, en.EnumValues[1].Value)
	}
}

func TestDataTypeUploadChunked(t *testing.T) {
	// One type only: a full-size first read must stop
	// after it, and a resume must come back empty.
	s := testServer(t)
	st := symbol.DataTypeEntry{
		Name: "ST_Only", TypeName: "ST_Only", Size: 12,
		BaseTypeId: 65,
		SubEntries: []symbol.DataTypeEntry{
			{Name: "age", TypeName: "DINT", Size: 4, BaseTypeId: symbol.DINT},
		},
	}
	if err := s.AddDataType(st); err != nil {
		t.Fatalf("AddDataType: %v", err)
	}
	first := symbol.DataTypeEntrySize(st)
	_, resp := call(t, s, ads.CmdRead,
		readPayload(ads.IGrpSymDTUpload, 0, uint32(first)))
	data := rpcRespData(t, resp)
	if len(data) != first {
		t.Fatalf("chunk length = %d, want %d", len(data), first)
	}
	// Resume at entry index 1: nothing left to serve.
	_, resp = call(t, s, ads.CmdRead,
		readPayload(ads.IGrpSymDTUpload, 0x80000001, 4096))
	data = rpcRespData(t, resp)
	if len(data) != 0 {
		t.Fatalf("resume blob = %d bytes, want 0", len(data))
	}
}

func TestAddDataTypeValidation(t *testing.T) {
	s := testServer(t)
	ok := symbol.DataTypeEntry{Name: "T", Size: 1}
	if err := s.AddDataType(ok); err != nil {
		t.Fatalf("AddDataType: %v", err)
	}
	err := s.AddDataType(ok)
	if err == nil {
		t.Fatal("duplicate accepted")
	}
	if code := ads.ErrorCode(err); code != ads.ErrDeviceExists.Code {
		t.Errorf("duplicate code = 0x%X, want 0x%X",
			code, ads.ErrDeviceExists.Code)
	}
	err = s.AddDataType(symbol.DataTypeEntry{})
	if err == nil {
		t.Fatal("empty name accepted")
	}
	if code := ads.ErrorCode(err); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("empty name code = 0x%X, want 0x%X",
			code, ads.ErrDeviceInvalidParam.Code)
	}
}
