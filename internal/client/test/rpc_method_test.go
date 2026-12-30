package client_test

import (
	"bytes"
	"encoding/binary"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// InvokeRpcMethod tests via the fake router: the TC3
// method-call shape (handle from "<path>#<method>",
// CmdReadWrite on 0xF005).

// addIn/addOut mirror a PLC method Add(iA, iB : DINT) : DINT.
type addIn struct {
	A int32
	B int32
}

type addOut struct {
	Sum int32
}

func TestInvokeRpcMethodAdd(t *testing.T) {
	var deleteHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdReadWrite:
			group, offset, readSize, _, writeData := parseReadWriteReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				if want := "MAIN.fbRpc#Add\x00"; string(writeData) != want {
					t.Errorf("handle name = %q, want %q", writeData, want)
				}
				return &fakeResp{payload: readDataPayload(u32LE(7))}
			case ads.IGrpSymValByHnd:
				if offset != 7 || readSize != 4 {
					t.Errorf("call = group %#x offset %d read %d, want 0xF005/7/4",
						group, offset, readSize)
					return &fakeResp{payload: readErrPayload(ads.ErrDeviceError.Code)}
				}
				want := []byte{20, 0, 0, 0, 22, 0, 0, 0}
				if !bytes.Equal(writeData, want) {
					t.Errorf("write data = %v, want %v", writeData, want)
				}
				return &fakeResp{payload: readDataPayload(u32LE(42))}
			}
		case ads.CmdWrite:
			group, _, _, data := parseReadReq(t, payload)
			if group == ads.IGrpSymReleaseHnd {
				if got := binary.LittleEndian.Uint32(data); got != 7 {
					t.Errorf("released handle = %d, want 7", got)
				}
				atomic.AddInt32(&deleteHits, 1)
				return &fakeResp{payload: okResult4()}
			}
		}
		return nil
	})

	in := addIn{A: 20, B: 22}
	out := addOut{}
	if err := c.InvokeRpcMethod("MAIN.fbRpc", "Add", &in, &out); err != nil {
		t.Fatalf("InvokeRpcMethod: %v", err)
	}
	if out.Sum != 42 {
		t.Errorf("out.Sum = %d, want 42", out.Sum)
	}
	if atomic.LoadInt32(&deleteHits) != 1 {
		t.Errorf("handle releases = %d, want 1", deleteHits)
	}
}

func TestInvokeRpcMethodNoParams(t *testing.T) {
	// A void method with nil in/out: empty write, zero read.
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdReadWrite:
			group, offset, readSize, writeSize, writeData := parseReadWriteReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(9))}
			case ads.IGrpSymValByHnd:
				if offset != 9 || readSize != 0 || writeSize != 0 || len(writeData) != 0 {
					t.Errorf("void call = offset %d read %d write %d data %v, "+
						"want 0xF005/9/0/0", offset, readSize, writeSize, writeData)
					return &fakeResp{payload: readErrPayload(ads.ErrDeviceError.Code)}
				}
				return &fakeResp{payload: readDataPayload(nil)}
			}
		case ads.CmdWrite:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSymReleaseHnd {
				return &fakeResp{payload: okResult4()}
			}
		}
		return nil
	})
	if err := c.InvokeRpcMethod("MAIN.fbRpc", "NoOp", nil, nil); err != nil {
		t.Fatalf("InvokeRpcMethod NoOp: %v", err)
	}
}

// wideIn/wideOut exercise every supported field kind.
type wideIn struct {
	B   bool
	S8  int8
	U16 uint16
	I64 int64
	F32 float32
	S   [4]byte   // STRING(3)
	W   [2]uint16 // WSTRING(1)
}

type wideOut struct {
	F64 float64
	U8  uint8
	I16 int16
}

func TestInvokeRpcMethodWideTypes(t *testing.T) {
	wantWrite := []byte{
		1,          // true
		0xfe,       // int8(-2)
		0x01, 0x02, // uint16(0x0201)
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, // int64(-1)
		0x00, 0x00, 0xC0, 0x3F, // float32(1.5)
		'h', 'i', 0, 0, // STRING(3)
		'w', 0, 0, 0, // WSTRING(1)
	}
	wantRead := []byte{
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x04, 0x40, // float64(2.5)
		9,          // uint8
		0xfd, 0xff, // int16(-3)
	}

	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdReadWrite:
			group, _, _, _, writeData := parseReadWriteReq(t, payload)
			switch group {
			case ads.IGrpSymHndByName:
				return &fakeResp{payload: readDataPayload(u32LE(3))}
			case ads.IGrpSymValByHnd:
				if !bytes.Equal(writeData, wantWrite) {
					t.Errorf("write data = %v, want %v", writeData, wantWrite)
				}
				return &fakeResp{payload: readDataPayload(wantRead)}
			}
		case ads.CmdWrite:
			group, _, _, _ := parseReadReq(t, payload)
			if group == ads.IGrpSymReleaseHnd {
				return &fakeResp{payload: okResult4()}
			}
		}
		return nil
	})

	in := wideIn{B: true, S8: -2, U16: 0x0201, I64: -1, F32: 1.5}
	in.S = [4]byte{'h', 'i', 0, 0}
	in.W = [2]uint16{'w', 0}
	out := wideOut{}
	if err := c.InvokeRpcMethod("MAIN.fbRpc", "Wide", &in, &out); err != nil {
		t.Fatalf("InvokeRpcMethod: %v", err)
	}
	if out.F64 != 2.5 || out.U8 != 9 || out.I16 != -3 {
		t.Errorf("out = %+v, want {2.5 9 -3}", out)
	}
}

func TestInvokeRpcMethodErrors(t *testing.T) {
	// Bad struct shapes must fail before any wire traffic.
	var wireHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		atomic.AddInt32(&wireHits, 1)
		return nil
	})

	type hidden struct{ a int32 }
	type badField struct{ S string }

	cases := []struct {
		name    string
		in, out any
	}{
		{"non-struct in", 42, nil},
		{"non-pointer out", nil, addOut{}},
		{"unexported field", &hidden{a: 1}, nil},
		{"string field", &badField{S: "x"}, nil},
	}
	for _, tc := range cases {
		if err := c.InvokeRpcMethod("MAIN.fbRpc", "Add", tc.in, tc.out); err == nil {
			t.Errorf("%s: expected an error", tc.name)
		}
	}
	if atomic.LoadInt32(&wireHits) != 0 {
		t.Errorf("wire hits = %d, want 0", wireHits)
	}

	// A short read image fails to decode.
	short := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdReadWrite:
			group, _, _, _, _ := parseReadWriteReq(t, payload)
			if group == ads.IGrpSymHndByName {
				return &fakeResp{payload: readDataPayload(u32LE(7))}
			}
			return &fakeResp{payload: readDataPayload([]byte{1, 2})}
		case ads.CmdWrite:
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	out := addOut{}
	if err := short.InvokeRpcMethod("MAIN.fbRpc", "Add", &addIn{A: 1, B: 2}, &out); err == nil {
		t.Error("short read image should fail")
	}

	// A PLC-side error propagates.
	failing := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdReadWrite:
			group, _, _, _, _ := parseReadWriteReq(t, payload)
			if group == ads.IGrpSymHndByName {
				return &fakeResp{payload: readDataPayload(u32LE(7))}
			}
			return &fakeResp{payload: readErrPayload(ads.ErrDeviceError.Code)}
		case ads.CmdWrite:
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})
	if err := failing.InvokeRpcMethod("MAIN.fbRpc", "Add", &addIn{}, &addOut{}); err == nil {
		t.Error("PLC error should propagate")
	}
}
