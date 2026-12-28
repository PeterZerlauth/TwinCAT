package client_test

import (
	"bytes"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// ReadReflect/WriteReflect tests via the fake router.

// rfPoint is the reflect test struct.
type rfPoint struct {
	X int32
	Y int32
}

// rfPointImage is {7, -1}'s 8-byte wire image.
var rfPointImage = []byte{7, 0, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF}

// rfPointBlob is the struct symbol's info blob.
func rfPointBlob() []byte {
	// IOffset 200 is an address, not the handle.
	return symEntryBlob("MAIN.pt", "BIGTYPE", 200, 8, ads.DTBigType)
}

func TestReadReflect(t *testing.T) {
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
			return &fakeResp{payload: readDataPayload(rfPointBlob())}
		case ads.IGrpSymValByHnd:
			if offset != 2 || size != 8 {
				t.Errorf("value read = offset %d size %d, want 2/8", offset, size)
			}
			return &fakeResp{payload: readDataPayload(rfPointImage)}
		}
		return nil
	})

	var pt rfPoint
	if err := c.ReadReflect("MAIN.pt", &pt); err != nil {
		t.Fatalf("ReadReflect: %v", err)
	}
	if pt != (rfPoint{X: 7, Y: -1}) {
		t.Errorf("ReadReflect = %+v, want {7 -1}", pt)
	}

	// The second read must reuse the cached info.
	var pt2 rfPoint
	if err := c.ReadReflect("MAIN.pt", &pt2); err != nil {
		t.Fatalf("second ReadReflect: %v", err)
	}
	if atomic.LoadInt32(&infoHits) != 1 {
		t.Errorf("info fetches = %d, want 1 (cached)", infoHits)
	}
}

func TestReadReflectScalar(t *testing.T) {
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
				symEntryBlob("MAIN.n", "DINT", 2, 4, ads.DTDInt))}
		case ads.IGrpSymValByHnd:
			if offset != 2 || size != 4 {
				t.Errorf("value read = offset %d size %d, want 2/4", offset, size)
			}
			return &fakeResp{payload: readDataPayload([]byte{42, 0, 0, 0})}
		}
		return nil
	})

	var n int32
	if err := c.ReadReflect("MAIN.n", &n); err != nil {
		t.Fatalf("ReadReflect: %v", err)
	}
	if n != 42 {
		t.Errorf("ReadReflect = %d, want 42", n)
	}
}

func TestReadReflectErrors(t *testing.T) {
	// Bad pointers fail before any wire traffic.
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		return nil
	})
	var pt rfPoint
	pPtr := &pt
	if err := c.ReadReflect("MAIN.pt", nil); err == nil {
		t.Error("ReadReflect(nil) should fail")
	}
	if err := c.ReadReflect("MAIN.pt", rfPoint{}); err == nil {
		t.Error("ReadReflect with a plain value should fail")
	}
	if err := c.ReadReflect("MAIN.pt", &pPtr); err == nil {
		t.Error("ReadReflect with a pointer-to-pointer should fail")
	}

	// A data-type mismatch fails before the value read.
	var valueHits int32
	drift := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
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
	var bad rfPoint
	if err := drift.ReadReflect("MAIN.n", &bad); err == nil {
		t.Error("ReadReflect across a type mismatch should fail")
	}
	if atomic.LoadInt32(&valueHits) != 0 {
		t.Error("ReadReflect read the value despite the type mismatch")
	}

	// A size mismatch fails the same way.
	sizeDrift := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		switch group {
		case ads.IGrpSymHndByName:
			return &fakeResp{payload: readDataPayload(u32LE(2))}
		case ads.IGrpSymInfoByNameEx:
			return &fakeResp{payload: readDataPayload(rfPointBlob())}
		}
		return nil
	})
	type rfTriple struct {
		X int32
		Y int32
		Z int32
	}
	var triple rfTriple
	if err := sizeDrift.ReadReflect("MAIN.pt", &triple); err == nil {
		t.Error("ReadReflect across a size mismatch should fail")
	}
}

func TestWriteReflect(t *testing.T) {
	var writeHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(rfPointBlob())}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 2 {
				t.Errorf("write = group %#x offset %d, want 0xF005 offset 2", group, offset)
				return &fakeResp{payload: writeErrPayload(ads.ErrDeviceError.Code)}
			}
			atomic.AddInt32(&writeHits, 1)
			if !bytes.Equal(data, rfPointImage) {
				t.Errorf("write data = %x, want %x", data, rfPointImage)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	// A plain value encodes as its base form.
	if err := c.WriteReflect("MAIN.pt", rfPoint{X: 7, Y: -1}); err != nil {
		t.Fatalf("WriteReflect: %v", err)
	}
	// A pointer encodes identically.
	pt := rfPoint{X: 7, Y: -1}
	if err := c.WriteReflect("MAIN.pt", &pt); err != nil {
		t.Fatalf("WriteReflect pointer: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 2 {
		t.Errorf("write hits = %d, want 2", writeHits)
	}
}

func TestWriteReflectScalar(t *testing.T) {
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(
					symEntryBlob("MAIN.n", "DINT", 2, 4, ads.DTDInt))}
			}
		case ads.CmdWrite:
			_, _, _, data := parseReadReq(t, payload)
			if !bytes.Equal(data, []byte{42, 0, 0, 0}) {
				t.Errorf("write data = %x, want 2a000000", data)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	if err := c.WriteReflect("MAIN.n", int32(42)); err != nil {
		t.Fatalf("WriteReflect: %v", err)
	}
}

func TestWriteReflectErrors(t *testing.T) {
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		return nil
	})
	if err := c.WriteReflect("MAIN.pt", nil); err == nil {
		t.Error("WriteReflect(nil) should fail")
	}
	// The platform int has no fixed wire size.
	if err := c.WriteReflect("MAIN.pt", int(5)); err == nil {
		t.Error("WriteReflect with a platform int should fail")
	}
	// A string has no fixed wire size.
	if err := c.WriteReflect("MAIN.pt", "hi"); err == nil {
		t.Error("WriteReflect with a string should fail")
	}

	// A type mismatch fails before any write.
	drift := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			group, _, _, _ := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(2))}
			case ads.IGrpSymInfoByNameEx:
				return &fakeResp{payload: readDataPayload(
					symEntryBlob("MAIN.n", "DINT", 2, 4, ads.DTDInt))}
			}
		case ads.CmdWrite:
			t.Error("WriteReflect wrote despite the type mismatch")
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	if err := drift.WriteReflect("MAIN.n", rfPoint{X: 1, Y: 2}); err == nil {
		t.Error("WriteReflect across a type mismatch should fail")
	}
}
