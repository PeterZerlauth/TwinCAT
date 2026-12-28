package client_test

import (
	"errors"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// API-surface tests for the read-into-buffer methods.

func TestReadIntoAPI(t *testing.T) {
	value := []byte{1, 2, 3, 4}
	c := newOpenFakeClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			group, _, size, tail := parseReadReq(t, payload)
			switch group {
			case ads.IGrpSymValByHnd:
				if size != 4 {
					t.Errorf("by-handle size = %d, want 4", size)
				}
				return &fakeResp{payload: readDataPayload(value)}
			case ads.IGrpSymValByName:
				if size != 4 || string(tail) != "MAIN.x" {
					t.Errorf("by-name size %d tail %q, want 4 MAIN.x", size, tail)
				}
				return &fakeResp{payload: readDataPayload(value)}
			case 0x4020:
				return &fakeResp{payload: readDataPayload(value)}
			}
		}
		return nil
	})

	buf := make([]byte, 4)
	if n, err := c.ReadByHandleInto(5, buf); err != nil || n != 4 || string(buf) != string(value) {
		t.Errorf("ReadByHandleInto = %d, %v, buf %v", n, err, buf)
	}
	if n, err := c.ReadByNameInto("MAIN.x", buf); err != nil || n != 4 || string(buf) != string(value) {
		t.Errorf("ReadByNameInto = %d, %v, buf %v", n, err, buf)
	}
	if n, err := c.ReadRawInto(0x4020, 0, buf); err != nil || n != 4 || string(buf) != string(value) {
		t.Errorf("ReadRawInto = %d, %v, buf %v", n, err, buf)
	}
}

func TestReadIntoAPIErrors(t *testing.T) {
	// A not-found result propagates through the Into API.
	notFound := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: readErrPayload(ads.ErrSymbolNotFound.Code)}
		}
		return nil
	})
	if _, err := notFound.ReadByHandleInto(99, make([]byte, 4)); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Errorf("not-found = %v, want ErrSymbolNotFound", err)
	}

	// An oversized response misses the decode target and
	// is rejected as an invalid size.
	over := newOpenFakeClient(t, func(hdr ads.Header, _ []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4, 5})}
		}
		return nil
	})
	if _, err := over.ReadByHandleInto(1, make([]byte, 4)); !errors.Is(err, ads.ErrInvalidSize) {
		t.Errorf("oversized = %v, want ErrInvalidSize", err)
	}
}
