package client

import (
	"bytes"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// The tests below drive Client.ReadStruct/WriteStruct against the scripted
// fake router (the api_test.go harness): the handler answers the handle
// lookup, the symbol info and the value read/write, and inspects the exact
// request payloads the client sent.

// structFields declares the test struct — DINT id, BOOL flag, STRING(6)
// name, REAL value, a packed 15-byte image — carrying the values the write
// tests use ({7, true, "hi", 1.5}). Reads ignore the values; writes encode
// them.
var structFields = []ads.StructField{
	ads.Field("id", ads.DTDInt, int32(7)),
	ads.Field("flag", ads.DTBool, true),
	ads.StringField("name", 6, "hi"),
	ads.Field("value", ads.DTReal, float32(1.5)),
}

// structImage is the 15-byte wire image of {7, true, "hi", 1.5}.
var structImage = []byte{
	7, 0, 0, 0,
	1,
	'h', 'i', 0, 0, 0, 0,
	0x00, 0x00, 0xC0, 0x3F,
}

// structInfoBlob is the symbol-info entry for the struct: a 15-byte BIGTYPE
// symbol on handle 2.
func structInfoBlob() []byte {
	return symEntryBlob("MAIN.st", "BIGTYPE", 2, uint32(len(structImage)), ads.DTBigType)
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

	// The second read reuses the cached info: no second info fetch.
	if _, err := c.ReadStruct("MAIN.st", structFields...); err != nil {
		t.Fatalf("second ReadStruct: %v", err)
	}
	if atomic.LoadInt32(&infoHits) != 1 {
		t.Errorf("info fetches = %d, want 1 (cached)", infoHits)
	}
}

func TestReadStructErrors(t *testing.T) {
	// A non-BIGTYPE symbol is not a struct: the client rejects it before
	// any value read.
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

	// A truncated image (the layout sums past what the symbol holds) fails
	// to decode.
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
		return &fakeResp{payload: readErrPayload(uint32(ads.ErrSymbolNotFound.Code))}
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
				return &fakeResp{payload: writeErrPayload(uint32(ads.ErrDeviceError.Code))}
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

	// A wrong field count fails client-side: the image would not match the
	// declared symbol size, and nothing goes on the wire.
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
