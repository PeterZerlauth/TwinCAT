package client_test

import (
	"encoding/binary"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

func TestReadValueWriteValue(t *testing.T) {
	blob := symEntryBlob("MAIN.n", "DINT", 200, 4, symbol.DINT)
	// IOffset 200 is an address, not the handle (2).
	value := []byte{42, 0, 0, 0}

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
				return &fakeResp{payload: readDataPayload(value)}
			}
		case ads.CmdWrite:
			group, offset, _, data := parseReadReq(t, payload)
			if group != ads.IGrpSymValByHnd || offset != 2 {
				t.Errorf("write = group %#x offset %d, want 0xF005/2", group, offset)
				return &fakeResp{payload: writeErrPayload(ads.ErrDeviceError.Code)}
			}
			atomic.AddInt32(&writeHits, 1)
			if len(data) != 4 || binary.LittleEndian.Uint32(data) != 9 {
				t.Errorf("write data = %v, want int32(9) LE", data)
			}
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	// ReadValue decodes the wire bytes as int32.
	v, err := client.ReadValue[int32](c, "MAIN.n")
	if err != nil {
		t.Fatalf("ReadValue: %v", err)
	}
	if v != 42 {
		t.Errorf("ReadValue = %d, want 42", v)
	}

	// WriteValue encodes and writes by handle.
	if err := client.WriteValue(c, "MAIN.n", int32(9)); err != nil {
		t.Fatalf("WriteValue: %v", err)
	}
	if atomic.LoadInt32(&writeHits) != 1 {
		t.Errorf("WriteValue wire hits = %d, want 1", writeHits)
	}
}

func TestReadValueMismatch(t *testing.T) {
	blob := symEntryBlob("MAIN.n", "DINT", 2, 4, symbol.DINT)
	value := []byte{42, 0, 0, 0}

	var valueHits, writeHits int32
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
				atomic.AddInt32(&valueHits, 1)
				return &fakeResp{payload: readDataPayload(value)}
			}
		case ads.CmdWrite:
			atomic.AddInt32(&writeHits, 1)
			return &fakeResp{payload: okResult4()}
		}
		return nil
	})

	// Same width, different ADS type: rejected.
	if _, err := client.ReadValue[uint32](c, "MAIN.n"); err == nil {
		t.Error("client.ReadValue[uint32] on DINT should fail")
	}
	// Different width: rejected.
	if _, err := client.ReadValue[int16](c, "MAIN.n"); err == nil {
		t.Error("client.ReadValue[int16] on DINT should fail")
	}
	// Mismatches fail before any value read or write.
	if err := client.WriteValue(c, "MAIN.n", float64(1)); err == nil {
		t.Error("WriteValue[float64] on DINT should fail")
	}
	if atomic.LoadInt32(&valueHits) != 0 || atomic.LoadInt32(&writeHits) != 0 {
		t.Error("mismatched Read/WriteValue reached the wire")
	}
	// Unsupported Go types fail before any wire traffic.
	if _, err := client.ReadValue[string](c, "MAIN.n"); err == nil {
		t.Error("client.ReadValue[string] should fail")
	}
	if err := client.WriteValue(c, "MAIN.n", []byte{1}); err == nil {
		t.Error("WriteValue[[]byte] should fail")
	}
	if atomic.LoadInt32(&valueHits) != 0 || atomic.LoadInt32(&writeHits) != 0 {
		t.Error("unsupported-type calls reached the wire")
	}
}

func TestReadValueUnknownSymbol(t *testing.T) {
	var valueHits int32
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId != ads.CmdRead {
			return nil
		}
		group, _, _, _ := parseReadReq(t, payload)
		if group == ads.IGrpSymHndByName {
			return &fakeResp{payload: readErrPayload(ads.ErrSymbolNotFound.Code)}
		}
		if group == ads.IGrpSymValByHnd {
			atomic.AddInt32(&valueHits, 1)
		}
		return nil
	})
	if _, err := client.ReadValue[int32](c, "MAIN.gone"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("ReadValue unknown = %v, want ErrSymbolNotFound", err)
	}
	if atomic.LoadInt32(&valueHits) != 0 {
		t.Error("ReadValue read the value despite the failed lookup")
	}
}
