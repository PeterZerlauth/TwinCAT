package client

import (
	"bytes"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// valueTestStruct is a packed PLC-struct fixture:
// DINT + REAL = 8 bytes, no padding.
type valueTestStruct struct {
	A int32
	B float32
}

func TestReadValueString(t *testing.T) {
	cases := []struct {
		typeName string
		dt       uint32
		size     int
		s        string
		encode   func(string, int) ([]byte, error)
	}{
		{"STRING", ads.DTString, 8, "hello", ads.EncodePlcString},
		{"WSTRING", ads.DTWString, 12, "hello", ads.EncodePlcWString},
	}
	for _, tc := range cases {
		t.Run(tc.typeName, func(t *testing.T) {
			name := "MAIN.str"
			blob := symEntryBlob(name, tc.typeName, 200, uint32(tc.size), tc.dt)
			wire, err := tc.encode(tc.s, tc.size)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			var writeHits int32
			c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
				switch hdr.CmdId {
				case ads.CmdRead:
					group, _, _, _ := parseReadReq(t, payload)
					switch group {
					case ads.IGrpSymHndByName:
						return &fakeResp{payload: readDataPayload(u32LE(2))}
					case ads.IGrpSymInfoByNameEx:
						return &fakeResp{payload: readDataPayload(blob)}
					case ads.IGrpSymValByHnd:
						return &fakeResp{payload: readDataPayload(wire)}
					}
				case ads.CmdWrite:
					group, offset, _, data := parseReadReq(t, payload)
					if group != ads.IGrpSymValByHnd || offset != 200 ||
						!bytes.Equal(data, wire) {
						t.Errorf("write = group %#x offset %d data %v", group, offset, data)
					}
					atomic.AddInt32(&writeHits, 1)
					return &fakeResp{payload: okResult4()}
				}
				return nil
			})

			got, err := ReadValue[string](c, name)
			if err != nil {
				t.Fatalf("ReadValue[string]: %v", err)
			}
			if got != tc.s {
				t.Errorf("ReadValue[string] = %q, want %q", got, tc.s)
			}
			if err := WriteValue(c, name, tc.s); err != nil {
				t.Fatalf("WriteValue: %v", err)
			}
			if atomic.LoadInt32(&writeHits) != 1 {
				t.Errorf("write hits = %d, want 1", writeHits)
			}
		})
	}
}

func TestReadValueStruct(t *testing.T) {
	fields := []ads.StructField{
		{Name: "A", DataType: ads.DTDInt, Value: int32(7)},
		{Name: "B", DataType: ads.DTReal, Value: float32(1.5)},
	}
	wire, err := ads.EncodeStructValue(fields, ads.FieldValues(fields))
	if err != nil {
		t.Fatalf("EncodeStructValue: %v", err)
	}
	name := "MAIN.st"
	blob := symEntryBlob(name, "ST_Test", 300, 8, ads.DTBigType)

	var writeHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(blob)}
			case ads.IGrpSymValByHnd:
				return &fakeResp{payload: readDataPayload(wire)}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 300 ||
				!bytes.Equal(data, wire) {
				t.Errorf("struct write = group %#x offset %d data %v", group, offset, data)
			}
			atomic.AddInt32(&writeHits, 1)
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	got, err := ReadValue[valueTestStruct](c, name)
	if err != nil {
		t.Fatalf("ReadValue[struct]: %v", err)
	}
	if got.A != 7 || got.B != 1.5 {
		t.Errorf("ReadValue[struct] = %+v, want {A:7 B:1.5}", got)
	}
	if err := WriteValue(c, name, valueTestStruct{7, 1.5}); err != nil {
		t.Fatalf("WriteValue[struct]: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Errorf("write hits = %d, want 1", writeHits)
	}

	// A 4-byte symbol cannot hold the 8-byte Go struct.
	small := symEntryBlob(name, "ST_Small", 300, 4, ads.DTBigType)
	var smallHits int32
	sc := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(small)}
		case ads.IGrpSymValByHnd:
			atomic.AddInt32(&smallHits, 1)
			return &fakeResp{payload: readDataPayload([]byte{0, 0, 0, 0})}
		}
		return nil
	})
	if _, err := ReadValue[valueTestStruct](sc, name); err == nil ||
		!strings.Contains(err.Error(), "sum to") {
		t.Errorf("size mismatch = %v, want a sum-to error", err)
	}
	if atomic.LoadInt32(&smallHits) != 0 {
		t.Error("size mismatch read the value")
	}
}

func TestReadValueStructFieldErrors(t *testing.T) {
	// A DINT symbol is not a BIGTYPE struct.
	blob := symEntryBlob("MAIN.st", "DINT", 300, 4, ads.DTDInt)
	var valueHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(blob)}
		case ads.IGrpSymValByHnd:
			atomic.AddInt32(&valueHits, 1)
			return &fakeResp{payload: readDataPayload([]byte{0, 0, 0, 0})}
		}
		return nil
	})

	type withUnexported struct {
		A int32
		b float32
	}
	// b is never read; touch it so staticcheck keeps the field.
	_ = withUnexported{}.b
	if _, err := ReadValue[withUnexported](c, "MAIN.st"); err == nil ||
		!strings.Contains(err.Error(), "unexported") {
		t.Errorf("unexported field = %v, want an unexported error", err)
	}

	type withString struct {
		A int32
		S string
	}
	if _, err := ReadValue[withString](c, "MAIN.st"); err == nil ||
		!strings.Contains(err.Error(), "not a supported scalar") {
		t.Errorf("string field = %v, want an unsupported-scalar error", err)
	}

	if _, err := ReadValue[valueTestStruct](c, "MAIN.st"); err == nil ||
		!strings.Contains(err.Error(), "not a BIGTYPE struct") {
		t.Errorf("non-BIGTYPE = %v, want a BIGTYPE error", err)
	}
	if atomic.LoadInt32(&valueHits) != 0 {
		t.Errorf("field-error cases read the value (%d)", valueHits)
	}
}
