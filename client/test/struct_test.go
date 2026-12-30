package client_test

import (
	"bytes"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// ReadStruct/WriteStruct tests via the fake router.

// structFields declares the test struct fields.
var structFields = []symbol.StructField{
	symbol.Field("id", symbol.DINT, int32(7)),
	symbol.Field("flag", symbol.BOOL, true),
	symbol.StringField("name", 6, "hi"),
	symbol.Field("value", symbol.REAL, float32(1.5)),
}

// structImage is the fields' 16-byte TC3-aligned image:
// DINT@0, BOOL@4, STRING@5, pad@11, REAL@12.
var structImage = []byte{
	7, 0, 0, 0,
	1,
	'h', 'i', 0, 0, 0, 0,
	0,
	0x00, 0x00, 0xC0, 0x3F,
}

// structInfoBlob is the struct's symbol-info blob.
func structInfoBlob() []byte {
	// IOffset 200 is an address, not the handle.
	return symEntryBlob("MAIN.st", "BIGTYPE", 200, uint32(len(structImage)), symbol.BIGTYPE)
}

func TestReadStruct(t *testing.T) {
	var infoHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, offset, size, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			atomic.AddInt32(&infoHits, 1)
			return &fakeResp{payload: readDataPayload(structInfoBlob())}
		case ads.IGrpSymValByHnd:
			if offset != 2 || size != uint32(len(structImage)) {
				t.Errorf("value read = group %#x offset %d size %d, want 0xF005/2/%d",
					group, offset, size, len(structImage))
			}
			return &fakeResp{payload: readDataPayload(structImage)}
		}
		return nil
	})

	got, err := c.ReadStruct("MAIN.st", structFields...)
	if err != nil {
		t.Fatalf("ReadStruct: %v", err)
	}
	if len(got) != 4 || got[0] != int32(7) || got[1] != true || got[2] != "hi" || got[3] != float32(1.5) {
		t.Errorf("ReadStruct = %v, want [7 true hi 1.5]", got)
	}

	// The second read must reuse the cached info.
	if _, err := c.ReadStruct("MAIN.st", structFields...); err != nil {
		t.Fatalf("second ReadStruct: %v", err)
	}
	if atomic.LoadInt32(&infoHits) != 1 {
		t.Errorf("info fetches = %d, want 1 (cached)", infoHits)
	}
}

func TestReadStructErrors(t *testing.T) {
	// A non-BIGTYPE symbol fails before any value read.
	var valueHits int32
	scalar := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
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
		case ads.IGrpSymValByHnd:
			atomic.AddInt32(&valueHits, 1)
			return &fakeResp{payload: readDataPayload([]byte{1, 0, 0, 0})}
		}
		return nil
	})
	if _, err := scalar.ReadStruct("MAIN.n", structFields...); err == nil {
		t.Error("ReadStruct on a DINT symbol should fail")
	}
	if atomic.LoadInt32(&valueHits) != 0 {
		t.Error("ReadStruct read the value despite the type mismatch")
	}

	// A truncated image fails to decode.
	partial := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(
				symEntryBlob("MAIN.st", "BIGTYPE", 2, 8, symbol.BIGTYPE))}
		case ads.IGrpSymValByHnd:
			return &fakeResp{payload: readDataPayload(make([]byte, 8))}
		}
		return nil
	})
	if _, err := partial.ReadStruct("MAIN.st", structFields...); err == nil {
		t.Error("ReadStruct with a truncated image should fail")
	}

	// An unknown symbol fails at the handle step.
	unknown := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		return &fakeResp{payload: readErrPayload(ads.ErrSymbolNotFound.Code)}
	})
	if _, err := unknown.ReadStruct("MAIN.nope", structFields...); err == nil {
		t.Error("ReadStruct on an unknown symbol should fail")
	}
}

func TestWriteStruct(t *testing.T) {
	var writeHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(structInfoBlob())}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 2 {
				t.Errorf("write = group %#x offset %d, want 0xF005 offset 2", group, offset)
				return &fakeResp{payload: writeErrPayload(ads.ErrDeviceError.Code)}
			}
			atomic.AddInt32(&writeHits, 1)
			if !bytes.Equal(data, structImage) {
				t.Errorf("write data = %x, want %x", data, structImage)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	if err := c.WriteStruct("MAIN.st", structFields...); err != nil {
		t.Fatalf("WriteStruct: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Errorf("write hits = %d, want 1", writeHits)
	}

	// A wrong field count fails before the wire.
	if err := c.WriteStruct("MAIN.st",
		symbol.Field("id", symbol.DINT, int32(7)),
		symbol.Field("flag", symbol.BOOL, true)); err == nil {
		t.Error("WriteStruct with the wrong field count should fail")
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Error("WriteStruct put a mismatched image on the wire")
	}

	// A non-BIGTYPE symbol is not a struct.
	scalar := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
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
	if err := scalar.WriteStruct("MAIN.n", structFields...); err == nil {
		t.Error("WriteStruct on a DINT symbol should fail")
	}
}

// layoutFields is the {DINT, BOOL, REAL} spec of the PLC's
// MAIN.stTest: 9 bytes packed, 12 aligned.
var layoutFields = []symbol.StructField{
	symbol.Field("counter", symbol.DINT, int32(7)),
	symbol.Field("flag", symbol.BOOL, true),
	symbol.Field("scale", symbol.REAL, float32(2.5)),
}

var (
	// Packed: Counter | Flag | Scale, no padding.
	layoutPackedImage = []byte{7, 0, 0, 0, 1, 0x00, 0x00, 0x20, 0x40}
	// Aligned: Counter@0, Flag@4, pad, Scale@8.
	layoutAlignedImage = []byte{7, 0, 0, 0, 1, 0, 0, 0, 0x00, 0x00, 0x20, 0x40}
)

// TestStructPackMode: SetPackMode picks the layout — the
// default is aligned (TC3 default; see TestReadStruct,
// which needs no setter); packed needs the setter. A size
// mismatch fails loudly with a SetPackMode hint.
func TestStructPackMode(t *testing.T) {
	cases := []struct {
		name   string
		layout symbol.StructLayout
		size   uint32
		image  []byte
		ok     bool
	}{
		{"aligned setter", symbol.LayoutAligned, 12, layoutAlignedImage, true},
		{"aligned rejects packed size", symbol.LayoutAligned, 9, layoutPackedImage, false},
		{"aligned rejects unknown size", symbol.LayoutAligned, 10, nil, false},
		{"packed setter", symbol.LayoutPacked, 9, layoutPackedImage, true},
		{"packed rejects aligned size", symbol.LayoutPacked, 12, layoutAlignedImage, false},
		{"packed rejects unknown size", symbol.LayoutPacked, 10, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var writeHits int32
			c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
				switch hdr.CmdId {
				case ads.CmdRead:
					group, _, size, _ := parseReadReq(t, payload)
					switch group {
					case ads.IGrpSymHndByName:
						return &fakeResp{payload: readDataPayload(u32LE(2))}
					case ads.IGrpSymInfoByNameEx:
						return &fakeResp{payload: readDataPayload(
							symEntryBlob("MAIN.st", "BIGTYPE", 200, tc.size, symbol.BIGTYPE))}
					case ads.IGrpSymValByHnd:
						if size != tc.size {
							t.Errorf("value read size = %d, want %d", size, tc.size)
						}
						return &fakeResp{payload: readDataPayload(tc.image)}
					}
				case ads.CmdWrite:
					_, _, _, data := parseReadReq(t, payload)
					atomic.AddInt32(&writeHits, 1)
					if !bytes.Equal(data, tc.image) {
						t.Errorf("write data = %x, want %x", data, tc.image)
					}
					return &fakeResp{payload: okResult4()}
				}
				return nil
			})
			c.SetPackMode(tc.layout)

			got, err := c.ReadStruct("MAIN.st", layoutFields...)
			if !tc.ok {
				if err == nil {
					t.Error("ReadStruct with an unmatched size should fail")
				} else if !strings.Contains(err.Error(), "SetPackMode") {
					t.Errorf("error = %q, want the SetPackMode hint", err)
				}
				if err := c.WriteStruct("MAIN.st", layoutFields...); err == nil {
					t.Error("WriteStruct with an unmatched size should fail")
				}
				if atomic.LoadInt32(&writeHits) != 0 {
					t.Error("WriteStruct put a mismatched image on the wire")
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadStruct: %v", err)
			}
			if len(got) != 3 || got[0] != int32(7) || got[1] != true || got[2] != float32(2.5) {
				t.Errorf("ReadStruct = %v, want [7 true 2.5]", got)
			}
			if err := c.WriteStruct("MAIN.st", layoutFields...); err != nil {
				t.Fatalf("WriteStruct: %v", err)
			}
			if atomic.LoadInt32(&writeHits) != 1 {
				t.Errorf("write hits = %d, want 1", writeHits)
			}
		})
	}
}

// nestedStructFields: {SINT, {DINT,DINT,DINT}} — the
// nested struct aligns to 4, so the aligned image is
// 16 bytes: s@0, a@4, b@8, c@12.
var nestedStructFields = []symbol.StructField{
	symbol.Field("s", symbol.SINT, int8(3)),
	symbol.NestedStructField("n", []symbol.StructField{
		symbol.Field("a", symbol.DINT, int32(1)),
		symbol.Field("b", symbol.DINT, int32(2)),
		symbol.Field("c", symbol.DINT, int32(3)),
	}),
}

var nestedStructImage = []byte{
	3, 0, 0, 0,
	1, 0, 0, 0,
	2, 0, 0, 0,
	3, 0, 0, 0,
}

func nestedInfoBlob(size uint32) []byte {
	return symEntryBlob("MAIN.nst", "BIGTYPE", 200, size, symbol.BIGTYPE)
}

func TestReadNestedStruct(t *testing.T) {
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, offset, size, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(
				nestedInfoBlob(uint32(len(nestedStructImage))))}
		case ads.IGrpSymValByHnd:
			if offset != 2 || size != uint32(len(nestedStructImage)) {
				t.Errorf("value read = offset %d size %d, want 2/16", offset, size)
			}
			return &fakeResp{payload: readDataPayload(nestedStructImage)}
		}
		return nil
	})
	got, err := c.ReadStruct("MAIN.nst", nestedStructFields...)
	if err != nil {
		t.Fatalf("ReadStruct: %v", err)
	}
	if len(got) != 2 || got[0] != int8(3) {
		t.Fatalf("ReadStruct = %v, want [3 nested]", got)
	}
	nested, ok := got[1].([]symbol.StructField)
	if !ok || len(nested) != 3 {
		t.Fatalf("nested = %v (%T), want 3 fields", got[1], got[1])
	}
	for i, want := range []int32{1, 2, 3} {
		if nested[i].Value != want {
			t.Errorf("nested[%d] = %+v, want value %d", i, nested[i], want)
		}
	}
}

func TestWriteNestedStruct(t *testing.T) {
	var written []byte
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(
					nestedInfoBlob(uint32(len(nestedStructImage))))}
			}
		case ads.CmdWrite:
			group, _, _, data := parseReadReq(t, payload)
			if group == ads.IGrpSymValByHnd {
				written = append([]byte(nil), data...)
				return &fakeResp{payload: okResult4()}
			}
		}
		return nil
	})
	if err := c.WriteStruct("MAIN.nst", nestedStructFields...); err != nil {
		t.Fatalf("WriteStruct: %v", err)
	}
	if !bytes.Equal(written, nestedStructImage) {
		t.Errorf("written = %x, want %x", written, nestedStructImage)
	}
}

// TestWriteNestedStructPacked writes a nested struct in
// LayoutPacked mode to a symbol declared 13 bytes; the
// packed image is s@0, a@1, b@5, c@9.
func TestWriteNestedStructPacked(t *testing.T) {
	const packedSize = 13
	var written []byte
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(
					nestedInfoBlob(packedSize))}
			}
		case ads.CmdWrite:
			group, _, _, data := parseReadReq(t, payload)
			if group == ads.IGrpSymValByHnd {
				written = append([]byte(nil), data...)
				return &fakeResp{payload: okResult4()}
			}
		}
		return nil
	})
	c.SetPackMode(symbol.LayoutPacked)
	if err := c.WriteStruct("MAIN.nst", nestedStructFields...); err != nil {
		t.Fatalf("WriteStruct packed: %v", err)
	}
	want := []byte{3, 1, 0, 0, 0, 2, 0, 0, 0, 3, 0, 0, 0}
	if !bytes.Equal(written, want) {
		t.Errorf("written = %x, want %x", written, want)
	}
}
