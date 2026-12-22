package client

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// The tests below drive Client.InvokeRpcMethod against a scripted fake
// router (the client_test.go harness): the handler answers the 0xF00E
// method-info query and the 0xF00D invocation, and inspects the exact
// request payloads the client sent.

// rpcInfoData builds a 0xF00E response body: {retDataType, retSize,
// inCount, per in (dataType, size), outCount, per out (dataType, size)},
// all u32 little-endian — the server's declaration wire format (server/rpc.go).
func rpcInfoData(retDT, retSize uint32, in, out []rpcParamInfo) []byte {
	var b []byte
	b = appendU32(b, retDT)
	b = appendU32(b, retSize)
	b = appendU32(b, uint32(len(in)))
	for _, p := range in {
		b = appendU32(b, p.dataType)
		b = appendU32(b, uint32(p.size))
	}
	b = appendU32(b, uint32(len(out)))
	for _, p := range out {
		b = appendU32(b, p.dataType)
		b = appendU32(b, uint32(p.size))
	}
	return b
}

// rpcErrPayload builds an 8-byte error response payload ({result, length=0}),
// the shape the server's read-error responses carry.
func rpcErrPayload(code uint32) []byte {
	p := make([]byte, 8)
	binary.LittleEndian.PutUint32(p[0:4], code)
	return p
}

// rpcTestClient connects a fake-routed client to the test target; the
// handler answers the RPC queries, the wrapper answers the port open.
func rpcTestClient(t *testing.T, handle func(ads.Header, []byte) *fakeResp) *Client {
	t.Helper()
	c := newFakeClient(t, time.Second, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdOpenPort {
			return &fakeResp{payload: ads.OpenPortResponse{Result: 0, Port: testPort}.Encode()}
		}
		return handle(hdr, payload)
	})
	if err := c.OpenPort(); err != nil {
		t.Fatalf("OpenPort: %v", err)
	}
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return c
}

func TestInvokeRpcMethodSum(t *testing.T) {
	var infoReqs, callReqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			infoReqs++
			group, _, _, tail := parseReadReq(t, payload)
			if group != ads.IGrpRpcMethodInfo {
				t.Errorf("info group = 0x%X, want 0xF00E", group)
			}
			if string(tail) != "MAIN.calc\x00Sum\x00" {
				t.Errorf("info tail = %q, want MAIN.calc\\0Sum\\0", tail)
			}
			return &fakeResp{payload: readDataPayload(
				rpcInfoData(ads.DTDInt, 4,
					[]rpcParamInfo{{ads.DTDInt, 4}, {ads.DTDInt, 4}}, nil))}
		case ads.CmdReadWrite:
			callReqs++
			group, _, readSize, _, writeData := parseReadWriteReq(t, payload)
			if group != ads.IGrpRpcCall {
				t.Errorf("call group = 0x%X, want 0xF00D", group)
			}
			if readSize == 0 {
				t.Errorf("call readSize = 0")
			}
			if callReqs == 1 {
				// First call (3, 4): {path\0 method\0 count=2 (4, 3LE) (4, 4LE)}
				want := "MAIN.calc\x00Sum\x00"
				want += string([]byte{2, 0, 0, 0})
				want += string([]byte{4, 0, 0, 0, 3, 0, 0, 0})
				want += string([]byte{4, 0, 0, 0, 4, 0, 0, 0})
				if string(writeData) != want {
					t.Errorf("call writeData = %x, want %x", writeData, []byte(want))
				}
			}
			// {retLen=4, 7 LE, outCount=0}
			return &fakeResp{payload: readDataPayload([]byte{
				4, 0, 0, 0, 7, 0, 0, 0, 0, 0, 0, 0})}
		}
		return nil
	})

	ret, out, err := c.InvokeRpcMethod("MAIN.calc", "Sum", int32(3), int32(4))
	if err != nil {
		t.Fatalf("InvokeRpcMethod: %v", err)
	}
	if ret != int32(7) {
		t.Errorf("ret = %v (%T), want int32(7)", ret, ret)
	}
	if len(out) != 0 {
		t.Errorf("out = %v, want empty", out)
	}

	// The second call must reuse the cached declaration: no new info query.
	if _, _, err := c.InvokeRpcMethod("MAIN.calc", "Sum", int32(10), int32(20)); err != nil {
		t.Fatalf("second InvokeRpcMethod: %v", err)
	}
	if infoReqs != 1 {
		t.Errorf("info queries = %d, want 1 (cached)", infoReqs)
	}
	if callReqs != 2 {
		t.Errorf("calls = %d, want 2", callReqs)
	}
}

func TestInvokeRpcMethodStringsAndOuts(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				ads.DTWString, 16,
				[]rpcParamInfo{{ads.DTString, 8}, {ads.DTBigType, 4}},
				[]rpcParamInfo{{ads.DTWord, 2}, {ads.DTBool, 1}}))}
		case ads.CmdReadWrite:
			_, _, _, _, writeData := parseReadWriteReq(t, payload)
			// The arguments must carry the STRING buffer and the raw BIGTYPE
			// image exactly as RpcEncodeParam produces them.
			argLabel, _ := ads.RpcEncodeParam(ads.DTString, 8, "ab")
			argData, _ := ads.RpcEncodeParam(ads.DTBigType, 4, []byte{1, 2, 3, 4})
			want := append([]byte("MAIN.calc\x00Format\x00"), 2, 0, 0, 0)
			want = append(want, u32Bytes(uint32(len(argLabel)))...)
			want = append(want, argLabel...)
			want = append(want, u32Bytes(uint32(len(argData)))...)
			want = append(want, argData...)
			if string(writeData) != string(want) {
				t.Errorf("call writeData = %x, want %x", writeData, want)
			}
			// {retLen=16, "ab=10" WSTRING buffer, outCount=2, (2, 10), (1, false)}
			retBuf := make([]byte, 16)
			for i, r := range "ab=10" { // UTF-16LE with NUL terminator
				retBuf[2*i] = byte(r)
			}
			data := []byte{16, 0, 0, 0}
			data = append(data, retBuf...)
			data = append(data, 2, 0, 0, 0)
			data = append(data, 2, 0, 0, 0, 10, 0) // out0: len 2, WORD 10
			data = append(data, 1, 0, 0, 0, 0)     // out1: len 1, BOOL false
			return &fakeResp{payload: readDataPayload(data)}
		}
		return nil
	})

	ret, out, err := c.InvokeRpcMethod("MAIN.calc", "Format", "ab", []byte{1, 2, 3, 4})
	if err != nil {
		t.Fatalf("InvokeRpcMethod: %v", err)
	}
	if ret != "ab=10" {
		t.Errorf("ret = %q, want %q", ret, "ab=10")
	}
	if len(out) != 2 {
		t.Fatalf("out = %v, want 2 entries", out)
	}
	if out[0] != uint16(10) {
		t.Errorf("out[0] = %v, want uint16(10)", out[0])
	}
	if out[1] != false {
		t.Errorf("out[1] = %v, want false", out[1])
	}
}

func TestInvokeRpcMethodVoidReturn(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(ads.DTVoid, 0, nil, nil))}
		case ads.CmdReadWrite:
			// {retLen=0, outCount=0}
			return &fakeResp{payload: readDataPayload([]byte{0, 0, 0, 0, 0, 0, 0, 0})}
		}
		return nil
	})
	ret, out, err := c.InvokeRpcMethod("MAIN.calc", "Ping")
	if err != nil {
		t.Fatalf("InvokeRpcMethod: %v", err)
	}
	if ret != nil {
		t.Errorf("ret = %v, want nil (void)", ret)
	}
	if len(out) != 0 {
		t.Errorf("out = %v, want empty", out)
	}
}

func TestInvokeRpcMethodUnknownMethod(t *testing.T) {
	var infoReqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			infoReqs++
			return &fakeResp{payload: rpcErrPayload(uint32(ads.ErrSymbolNotFound.Code))}
		}
		return nil
	})
	_, _, err := c.InvokeRpcMethod("MAIN.calc", "Nope")
	if !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Fatalf("error = %v, want ErrSymbolNotFound", err)
	}
	// The failed query must not be cached: a second call queries again.
	if _, _, err := c.InvokeRpcMethod("MAIN.calc", "Nope"); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Fatalf("second error = %v, want ErrSymbolNotFound", err)
	}
	if infoReqs != 2 {
		t.Errorf("info queries = %d, want 2 (failure not cached)", infoReqs)
	}
}

func TestInvokeRpcMethodCallErrorPropagates(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(
				rpcInfoData(ads.DTDInt, 4, []rpcParamInfo{{ads.DTDInt, 4}}, nil))}
		case ads.CmdReadWrite:
			return &fakeResp{payload: rpcErrPayload(uint32(ads.ErrDeviceBusy.Code))}
		}
		return nil
	})
	_, _, err := c.InvokeRpcMethod("MAIN.calc", "Busy", int32(1))
	if !errors.Is(err, ads.ErrDeviceBusy) {
		t.Fatalf("error = %v, want ErrDeviceBusy", err)
	}
}

func TestInvokeRpcMethodValidation(t *testing.T) {
	var reqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		reqs++
		return nil
	})
	if _, _, err := c.InvokeRpcMethod("", "Sum"); err == nil {
		t.Errorf("empty path: want error")
	}
	if _, _, err := c.InvokeRpcMethod("MAIN.calc", ""); err == nil {
		t.Errorf("empty method: want error")
	}
	if reqs != 0 {
		t.Errorf("wire traffic = %d requests, want 0 for invalid names", reqs)
	}
}

func TestInvokeRpcMethodArgCountMismatch(t *testing.T) {
	var callReqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				ads.DTDInt, 4,
				[]rpcParamInfo{{ads.DTDInt, 4}, {ads.DTDInt, 4}}, nil))}
		case ads.CmdReadWrite:
			callReqs++
			return nil
		}
		return nil
	})
	_, _, err := c.InvokeRpcMethod("MAIN.calc", "Sum", int32(1))
	if err == nil {
		t.Fatalf("wrong argument count: want error")
	}
	if callReqs != 0 {
		t.Errorf("calls = %d, want 0 (mismatch fails client-side)", callReqs)
	}
}

func TestInvokeRpcMethodTruncatedResponse(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				ads.DTDInt, 4, []rpcParamInfo{{ads.DTDInt, 4}}, nil))}
		case ads.CmdReadWrite:
			// retLen claims 4 bytes but only 2 follow, then nothing else.
			return &fakeResp{payload: readDataPayload([]byte{4, 0, 0, 0, 1, 2})}
		}
		return nil
	})
	_, _, err := c.InvokeRpcMethod("MAIN.calc", "Sum", int32(1))
	if err == nil {
		t.Fatalf("truncated response: want error")
	}
}

func TestInvokeRpcMethodBadDeclaration(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			// Trailing garbage after a valid declaration.
			return &fakeResp{payload: readDataPayload(append(
				rpcInfoData(ads.DTVoid, 0, nil, nil), 0xFF))}
		}
		return nil
	})
	if _, _, err := c.InvokeRpcMethod("MAIN.calc", "Ping"); err == nil {
		t.Fatalf("declaration with trailing bytes: want error")
	}
}

// u32Bytes builds a little-endian u32 (test-local alias; client_test.go's
// helper lives in the server package).
func u32Bytes(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}
