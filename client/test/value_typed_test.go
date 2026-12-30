package client_test

import (
	"bytes"
	"sync/atomic"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

func TestReadValueString(t *testing.T) {
	cases := []struct {
		typeName string
		dt       uint32
		size     int
		s        string
		encode   func(string, int) ([]byte, error)
	}{
		{"STRING", symbol.STRING, 8, "hello", symbol.EncodePlcString},
		{"WSTRING", symbol.WSTRING, 12, "hello", symbol.EncodePlcWString},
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
					// Writes target the 0xF003 handle (2), not
					// the upload's IOffset (200).
					if group != ads.IGrpSymValByHnd || offset != 2 ||
						!bytes.Equal(data, wire) {
						t.Errorf("write = group %#x offset %d data %v", group, offset, data)
					}
					atomic.AddInt32(&writeHits, 1)
					return &fakeResp{payload: okResult4()}
				}
				return nil
			})

			got, err := client.ReadValue[string](c, name)
			if err != nil {
				t.Fatalf("client.ReadValue[string]: %v", err)
			}
			if got != tc.s {
				t.Errorf("client.ReadValue[string] = %q, want %q", got, tc.s)
			}
			if err := client.WriteValue(c, name, tc.s); err != nil {
				t.Fatalf("WriteValue: %v", err)
			}
			if atomic.LoadInt32(&writeHits) != 1 {
				t.Errorf("write hits = %d, want 1", writeHits)
			}
		})
	}
}
