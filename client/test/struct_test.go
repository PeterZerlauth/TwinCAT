package client_test

import (
	"bytes"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// ReadStruct/WriteStruct tests via the fake router.

// structFields declares the test struct fields.
var structFields = []ads.StructField{
	ads.Field("id", ads.DTDInt, int32(7)),
	ads.Field("flag", ads.DTBool, true),
	ads.StringField("name", 6, "hi"),
	ads.Field("value", ads.DTReal, float32(1.5)),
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
	return symEntryBlob("MAIN.st", "BIGTYPE", 200, uint32(len(structImage)), ads.DTBigType)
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
				symEntryBlob("MAIN.n", "DINT", 2, 4, ads.DTDInt))}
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
				symEntryBlob("MAIN.st", "BIGTYPE", 2, 8, ads.DTBigType))}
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
		ads.Field("id", ads.DTDInt, int32(7)),
		ads.Field("flag", ads.DTBool, true)); err == nil {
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
				symEntryBlob("MAIN.n", "DINT", 2, 4, ads.DTDInt))}
		}
		return nil
	})
	if err := scalar.WriteStruct("MAIN.n", structFields...); err == nil {
		t.Error("WriteStruct on a DINT symbol should fail")
	}
}

// layoutFields is the {DINT, BOOL, REAL} spec of the PLC's
// MAIN.stTest: 9 bytes packed, 12 aligned.
var layoutFields = []ads.StructField{
	ads.Field("counter", ads.DTDInt, int32(7)),
	ads.Field("flag", ads.DTBool, true),
	ads.Field("scale", ads.DTReal, float32(2.5)),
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
		layout ads.StructLayout
		size   uint32
		image  []byte
		ok     bool
	}{
		{"aligned setter", ads.LayoutAligned, 12, layoutAlignedImage, true},
		{"aligned rejects packed size", ads.LayoutAligned, 9, layoutPackedImage, false},
		{"aligned rejects unknown size", ads.LayoutAligned, 10, nil, false},
		{"packed setter", ads.LayoutPacked, 9, layoutPackedImage, true},
		{"packed rejects aligned size", ads.LayoutPacked, 12, layoutAlignedImage, false},
		{"packed rejects unknown size", ads.LayoutPacked, 10, nil, false},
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
							symEntryBlob("MAIN.st", "BIGTYPE", 200, tc.size, ads.DTBigType))}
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
