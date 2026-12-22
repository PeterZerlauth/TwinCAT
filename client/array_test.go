package client

import (
	"bytes"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// The tests below drive Client.ReadArray/WriteArray against the scripted
// fake router (the api_test.go harness): the handler answers the handle
// lookup, the symbol info and the value read/write, and inspects the exact
// request payloads the client sent.

// arrImage is the 12-byte wire image of ARRAY[0..2] OF DINT {1, 2, 3}.
var arrImage = []byte{1, 0, 0, 0, 2, 0, 0, 0, 3, 0, 0, 0}

// arrInfoBlob is the symbol-info entry for the array: a 12-byte BIGTYPE
// symbol on handle 2.
func arrInfoBlob() []byte {
	return symEntryBlob("MAIN.arr", "BIGTYPE", 2, 12, ads.DTBigType)
}

func TestReadArray(t *testing.T) {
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
			return &fakeResp{payload: readDataPayload(arrInfoBlob())}
		case ads.IGrpSymValByHnd:
			if offset != 2 || size != 12 {
				t.Errorf("value read = group %#x offset %d size %d, want 0xF005/2/12", group, offset, size)
			}
			return &fakeResp{payload: readDataPayload(arrImage)}
		}
		return nil
	})

	got, err := c.ReadArray("MAIN.arr", ads.DTDInt)
	if err != nil {
		t.Fatalf("ReadArray: %v", err)
	}
	if len(got) != 3 || got[0] != int32(1) || got[1] != int32(2) || got[2] != int32(3) {
		t.Errorf("ReadArray = %v (%T), want [1 2 3] as int32", got, got)
	}

	// The second read reuses the cached info: no second info fetch.
	if _, err := c.ReadArray("MAIN.arr", ads.DTDInt); err != nil {
		t.Fatalf("second ReadArray: %v", err)
	}
	if atomic.LoadInt32(&infoHits) != 1 {
		t.Errorf("info fetches = %d, want 1 (cached)", infoHits)
	}
}

func TestReadArrayErrors(t *testing.T) {
	// A non-BIGTYPE symbol is not an array: the client rejects it before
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
	if _, err := scalar.ReadArray("MAIN.n", ads.DTDInt); err == nil {
		t.Error("ReadArray on a DINT symbol should fail")
	}
	if atomic.LoadInt32(&valueHits) != 0 {
		t.Error("ReadArray read the value despite the type mismatch")
	}

	// A symbol whose size is not a whole number of elements fails to
	// decode.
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
				symEntryBlob("MAIN.arr", "BIGTYPE", 2, 10, ads.DTBigType))}
		case ads.IGrpSymValByHnd:
			return &fakeResp{payload: readDataPayload(make([]byte, 10))}
		}
		return nil
	})
	if _, err := partial.ReadArray("MAIN.arr", ads.DTDInt); err == nil {
		t.Error("ReadArray with a partial element should fail")
	}

	// An unknown element type is rejected by the codec.
	unknownDT := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(arrInfoBlob())}
		case ads.IGrpSymValByHnd:
			return &fakeResp{payload: readDataPayload(arrImage)}
		}
		return nil
	})
	if _, err := unknownDT.ReadArray("MAIN.arr", 0x77); err == nil {
		t.Error("ReadArray with an unknown element type should fail")
	}

	// An unknown symbol fails at the handle step.
	unknown := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		return &fakeResp{payload: readErrPayload(uint32(ads.ErrSymbolNotFound.Code))}
	})
	if _, err := unknown.ReadArray("MAIN.nope", ads.DTDInt); err == nil {
		t.Error("ReadArray on an unknown symbol should fail")
	}
}

func TestWriteArray(t *testing.T) {
	var writeHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(arrInfoBlob())}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 2 {
				t.Errorf("write = group %#x offset %d, want 0xF005 offset 2", group, offset)
				return &fakeResp{payload: writeErrPayload(uint32(ads.ErrDeviceError.Code))}
			}
			atomic.AddInt32(&writeHits, 1)
			if !bytes.Equal(data, arrImage) {
				t.Errorf("write data = %x, want %x", data, arrImage)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	if err := c.WriteArray("MAIN.arr", ads.DTDInt, []any{int32(1), int32(2), int32(3)}); err != nil {
		t.Fatalf("WriteArray: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Errorf("write hits = %d, want 1", writeHits)
	}

	// A wrong element count fails client-side: the image would not match
	// the declared symbol size, and nothing goes on the wire.
	if err := c.WriteArray("MAIN.arr", ads.DTDInt, []any{int32(1), int32(2)}); err == nil {
		t.Error("WriteArray with the wrong element count should fail")
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Error("WriteArray put a mismatched image on the wire")
	}

	// A variable-size element type is rejected by the codec, also before
	// any wire traffic.
	if err := c.WriteArray("MAIN.arr", ads.DTString, []any{"hi"}); err == nil {
		t.Error("WriteArray with a STRING element type should fail")
	}

	// A non-BIGTYPE symbol is not an array.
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
	if err := scalar.WriteArray("MAIN.n", ads.DTDInt, []any{int32(1)}); err == nil {
		t.Error("WriteArray on a DINT symbol should fail")
	}
}
