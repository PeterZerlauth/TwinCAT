package client_test

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Struct-based RPC invocation tests on the scripted fake.

// testParamInfo mirrors the client's cached RPC
// parameter declaration (data type and buffer size).
type testParamInfo struct {
	dataType uint32
	size     int
}

// appendU32 appends v as a little-endian u32 to b.
func appendU32(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

// rpcInfoData builds a 0xF012 method-info response.
func rpcInfoData(retDT, retSize uint32, in, out []testParamInfo) []byte {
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

// rpcErrPayload builds an 8-byte error payload.
func rpcErrPayload(code uint32) []byte {
	p := make([]byte, 8)
	binary.LittleEndian.PutUint32(p[0:4], code)
	return p
}

// rpcTestClient connects a fake-routed client.
func rpcTestClient(t *testing.T, handle func(ads.Header, []byte) *fakeResp) *client.Client {
	t.Helper()
	c := newFakeClient(t, time.Second, handle)
	if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return c
}

// sumIn carries two DINT arguments.
type sumIn struct {
	A, B int32
}

// sumOut carries the DINT return value.
type sumOut struct {
	Ret int32
}

func TestInvokeRpcSum(t *testing.T) {
	var infoReqs, callReqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			infoReqs++
			group, _, _, tail := parseReadReq(t, payload)
			if group != ads.IGrpRpcMethodInfo {
				t.Errorf("info group = 0x%X, want 0xF012", group)
			}
			if string(tail) != "MAIN.calc\x00Sum\x00" {
				t.Errorf("info tail = %q, want MAIN.calc\\0Sum\\0", tail)
			}
			return &fakeResp{payload: readDataPayload(
				rpcInfoData(symbol.DINT, 4,
					[]testParamInfo{{symbol.DINT, 4}, {symbol.DINT, 4}}, nil))}
		case ads.CmdReadWrite:
			callReqs++
			group, _, readSize, _, writeData := parseReadWriteReq(t, payload)
			if group != ads.IGrpRpcCall {
				t.Errorf("call group = 0x%X, want 0xF011", group)
			}
			if readSize == 0 {
				t.Errorf("call readSize = 0")
			}
			if callReqs == 1 {
				// First call: (3, 4) args, count=2.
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

	in := sumIn{A: 3, B: 4}
	var out sumOut
	if err := c.InvokeRpc("MAIN.calc", "Sum", &in, &out); err != nil {
		t.Fatalf("InvokeRpc: %v", err)
	}
	if out.Ret != int32(7) {
		t.Errorf("Ret = %v, want int32(7)", out.Ret)
	}

	// The second call must reuse the cached info.
	in2 := sumIn{A: 10, B: 20}
	var out2 sumOut
	if err := c.InvokeRpc("MAIN.calc", "Sum", &in2, &out2); err != nil {
		t.Fatalf("second InvokeRpc: %v", err)
	}
	if infoReqs != 1 {
		t.Errorf("info queries = %d, want 1 (cached)", infoReqs)
	}
	if callReqs != 2 {
		t.Errorf("calls = %d, want 2", callReqs)
	}
}

func TestInvokeRpcStringsAndOuts(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.WSTRING, 16,
				[]testParamInfo{{symbol.STRING, 8}, {symbol.BIGTYPE, 4}},
				[]testParamInfo{{symbol.WORD, 2}, {symbol.BOOL, 1}}))}
		case ads.CmdReadWrite:
			_, _, _, _, writeData := parseReadWriteReq(t, payload)
			// Args carry the STRING buffer and BIGTYPE image.
			argLabel, _ := symbol.RpcEncodeParam(symbol.STRING, 8, "ab")
			argData, _ := symbol.RpcEncodeParam(symbol.BIGTYPE, 4, []byte{1, 2, 3, 4})
			want := append([]byte("MAIN.calc\x00Format\x00"), 2, 0, 0, 0)
			want = append(want, u32Bytes(uint32(len(argLabel)))...)
			want = append(want, argLabel...)
			want = append(want, u32Bytes(uint32(len(argData)))...)
			want = append(want, argData...)
			if string(writeData) != string(want) {
				t.Errorf("call writeData = %x, want %x", writeData, want)
			}
			// retLen=16, WSTRING "ab=10", 2 outs.
			retBuf := make([]byte, 16)
			for i, r := range "ab=10" { // UTF-16LE with NUL terminator
				retBuf[2*i] = byte(r)
			}
			data := make([]byte, 0, 4+len(retBuf)+4+6+5)
			data = append(data, 16, 0, 0, 0)
			data = append(data, retBuf...)
			data = append(data, 2, 0, 0, 0)
			data = append(data, 2, 0, 0, 0, 10, 0) // out0: len 2, WORD 10
			data = append(data, 1, 0, 0, 0, 0)     // out1: len 1, BOOL false
			return &fakeResp{payload: readDataPayload(data)}
		}
		return nil
	})

	type fmtIn struct {
		Label string
		Blob  []byte
	}
	type fmtOut struct {
		Ret  string
		Num  uint16
		Flag bool
	}
	in := fmtIn{Label: "ab", Blob: []byte{1, 2, 3, 4}}
	var out fmtOut
	if err := c.InvokeRpc("MAIN.calc", "Format", &in, &out); err != nil {
		t.Fatalf("InvokeRpc: %v", err)
	}
	if out.Ret != "ab=10" {
		t.Errorf("Ret = %q, want %q", out.Ret, "ab=10")
	}
	if out.Num != uint16(10) {
		t.Errorf("Num = %v, want uint16(10)", out.Num)
	}
	if out.Flag != false {
		t.Errorf("Flag = %v, want false", out.Flag)
	}
}

func TestInvokeRpcCharArrays(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.STRING, 8,
				[]testParamInfo{{symbol.STRING, 8}, {symbol.WSTRING, 8}},
				[]testParamInfo{{symbol.STRING, 8}, {symbol.WSTRING, 8}}))}
		case ads.CmdReadWrite:
			_, _, _, _, writeData := parseReadWriteReq(t, payload)
			// STRING sent as raw [8]byte image, WSTRING as
			// raw little-endian [4]uint16 image.
			want := "MAIN.calc\x00Copy\x00"
			want += string([]byte{2, 0, 0, 0})
			want += string([]byte{8, 0, 0, 0, 'a', 'b', 'c', 'd', 'e', 'f', 'g', 0})
			want += string([]byte{8, 0, 0, 0, 'w', 0, 'x', 0, 0, 0, 0, 0})
			if string(writeData) != want {
				t.Errorf("call writeData = %x, want %x", writeData, []byte(want))
			}
			// ret: 8 bytes "ret\0\0\0\0"; out0: 8 raw bytes,
			// out1: 8 raw bytes (WSTRING).
			data := make([]byte, 0, 40)
			data = append(data, 8, 0, 0, 0, 'r', 'e', 't', 0, 0, 0, 0, 0)
			data = append(data, 2, 0, 0, 0)
			data = append(data, 8, 0, 0, 0, 'o', 'n', 'e', 0, 0, 0, 0, 0)
			data = append(data, 8, 0, 0, 0, 't', 0, 'w', 0, 'o', 0, 0, 0)
			return &fakeResp{payload: readDataPayload(data)}
		}
		return nil
	})

	type copyIn struct {
		S [8]byte
		W [4]uint16
	}
	type copyOut struct {
		Ret [8]byte
		O0  [8]byte
		O1  [4]uint16
	}
	var in copyIn
	copy(in.S[:], "abcdefg")
	in.W[0], in.W[1] = 'w', 'x'
	var out copyOut
	if err := c.InvokeRpc("MAIN.calc", "Copy", &in, &out); err != nil {
		t.Fatalf("InvokeRpc: %v", err)
	}
	if string(out.Ret[:3]) != "ret" || out.Ret[3] != 0 {
		t.Errorf("Ret = %v, want \"ret\" NUL-padded", out.Ret)
	}
	if string(out.O0[:3]) != "one" || out.O0[3] != 0 {
		t.Errorf("O0 = %v, want \"one\" NUL-padded", out.O0)
	}
	if out.O1[0] != 't' || out.O1[1] != 'w' || out.O1[2] != 'o' || out.O1[3] != 0 {
		t.Errorf("O1 = %v, want ['t' 'w' 'o' 0]", out.O1)
	}
}

func TestInvokeRpcVoid(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(symbol.VOID, 0, nil, nil))}
		case ads.CmdReadWrite:
			// {retLen=0, outCount=0}
			return &fakeResp{payload: readDataPayload([]byte{0, 0, 0, 0, 0, 0, 0, 0})}
		}
		return nil
	})
	if err := c.InvokeRpc("MAIN.calc", "Ping", nil, nil); err != nil {
		t.Fatalf("InvokeRpc: %v", err)
	}
	// A typed nil also counts as absent.
	var nilIn *sumIn
	var nilOut *sumOut
	if err := c.InvokeRpc("MAIN.calc", "Ping", nilIn, nilOut); err != nil {
		t.Fatalf("typed-nil InvokeRpc: %v", err)
	}
}

func TestInvokeRpcUnknownMethod(t *testing.T) {
	var infoReqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			infoReqs++
			return &fakeResp{payload: rpcErrPayload(ads.ErrSymbolNotFound.Code)}
		}
		return nil
	})
	if err := c.InvokeRpc("MAIN.calc", "Nope", nil, nil); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Fatalf("error = %v, want ErrSymbolNotFound", err)
	}
	// A failed query is not cached.
	if err := c.InvokeRpc("MAIN.calc", "Nope", nil, nil); !errors.Is(err, ads.ErrSymbolNotFound) {
		t.Fatalf("second error = %v, want ErrSymbolNotFound", err)
	}
	if infoReqs != 2 {
		t.Errorf("info queries = %d, want 2 (failure not cached)", infoReqs)
	}
}

func TestInvokeRpcCallErrorPropagates(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(
				rpcInfoData(symbol.DINT, 4, []testParamInfo{{symbol.DINT, 4}}, nil))}
		case ads.CmdReadWrite:
			return &fakeResp{payload: rpcErrPayload(ads.ErrDeviceBusy.Code)}
		}
		return nil
	})
	type oneIn struct{ A int32 }
	var in oneIn
	var out sumOut
	if err := c.InvokeRpc("MAIN.calc", "Busy", &in, &out); !errors.Is(err, ads.ErrDeviceBusy) {
		t.Fatalf("error = %v, want ErrDeviceBusy", err)
	}
}

// badIn has an unexported field.
type badIn struct {
	//lint:ignore U1000 deliberately unexported
	secret int
}

func TestInvokeRpcValidation(t *testing.T) {
	var reqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		reqs++
		return nil
	})
	var in sumIn
	var out sumOut
	if err := c.InvokeRpc("", "Sum", &in, &out); err == nil {
		t.Errorf("empty path: want error")
	}
	if err := c.InvokeRpc("MAIN.calc", "", &in, &out); err == nil {
		t.Errorf("empty method: want error")
	}
	// Non-pointer struct values are rejected.
	if err := c.InvokeRpc("MAIN.calc", "Sum", sumIn{}, &out); err == nil {
		t.Errorf("value in: want error")
	}
	// Pointer to non-struct is rejected.
	n := 5
	if err := c.InvokeRpc("MAIN.calc", "Sum", &in, &n); err == nil {
		t.Errorf("pointer to int out: want error")
	}
	// Unexported fields are rejected.
	if err := c.InvokeRpc("MAIN.calc", "Sum", &badIn{}, &out); err == nil {
		t.Errorf("unexported field: want error")
	}
	if reqs != 0 {
		t.Errorf("wire traffic = %d requests, want 0 for invalid names", reqs)
	}
}

func TestInvokeRpcCountMismatch(t *testing.T) {
	var callReqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.DINT, 4,
				[]testParamInfo{{symbol.DINT, 4}, {symbol.DINT, 4}}, nil))}
		case ads.CmdReadWrite:
			callReqs++
			return nil
		}
		return nil
	})
	// One field for two declared IN parameters.
	type oneIn struct{ A int32 }
	var in oneIn
	var out sumOut
	if err := c.InvokeRpc("MAIN.calc", "Sum", &in, &out); err == nil {
		t.Errorf("count mismatch: want error")
	}
	// Missing output struct for a declared return value.
	var in2 sumIn
	if err := c.InvokeRpc("MAIN.calc", "Sum", &in2, nil); err == nil {
		t.Errorf("nil out with declared ret: want error")
	}
	if callReqs != 0 {
		t.Errorf("calls = %d, want 0 (mismatch fails client-side)", callReqs)
	}
}

func TestInvokeRpcTypeMismatch(t *testing.T) {
	var callReqs int
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.DINT, 4,
				[]testParamInfo{{symbol.DINT, 4}},
				[]testParamInfo{{symbol.STRING, 8}}))}
		case ads.CmdReadWrite:
			callReqs++
			return nil
		}
		return nil
	})
	type goodOut struct {
		Ret int32
		O0  [8]byte
	}
	// IN field type wrong (string for declared DINT).
	type inBad struct {
		A string
	}
	in := inBad{A: "x"}
	var out goodOut
	if err := c.InvokeRpc("MAIN.calc", "Mixed", &in, &out); err == nil {
		t.Errorf("IN type mismatch: want error")
	}
	// OUT field type wrong (int32 for declared STRING).
	type outBad struct {
		Ret int32
		O0  int32
	}
	type inGood struct{ A int32 }
	var in2 inGood
	var out2 outBad
	if err := c.InvokeRpc("MAIN.calc", "Mixed", &in2, &out2); err == nil {
		t.Errorf("OUT type mismatch: want error")
	}
	if callReqs != 0 {
		t.Errorf("calls = %d, want 0 (type mismatch fails client-side)", callReqs)
	}
}

func TestInvokeRpcTruncatedResponse(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.DINT, 4, []testParamInfo{{symbol.DINT, 4}}, nil))}
		case ads.CmdReadWrite:
			// retLen claims 4 bytes but only 2 follow.
			return &fakeResp{payload: readDataPayload([]byte{4, 0, 0, 0, 1, 2})}
		}
		return nil
	})
	var in sumIn
	var out sumOut
	if err := c.InvokeRpc("MAIN.calc", "Sum", &in, &out); err == nil {
		t.Fatalf("truncated response: want error")
	}
}

func TestInvokeRpcBadDeclaration(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		if hdr.CmdId == ads.CmdRead {
			// Trailing garbage after a valid declaration.
			return &fakeResp{payload: readDataPayload(append(
				rpcInfoData(symbol.VOID, 0, nil, nil), 0xFF))}
		}
		return nil
	})
	if err := c.InvokeRpc("MAIN.calc", "Ping", nil, nil); err == nil {
		t.Fatalf("declaration with trailing bytes: want error")
	}
}

// myInt32 is a named scalar type.
type myInt32 int32

func TestInvokeRpcNamedScalarTypes(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.DINT, 4, []testParamInfo{{symbol.DINT, 4}}, nil))}
		case ads.CmdReadWrite:
			want := "MAIN.calc\x00Sum\x00"
			want += string([]byte{1, 0, 0, 0})
			want += string([]byte{4, 0, 0, 0, 9, 0, 0, 0})
			_, _, _, _, writeData := parseReadWriteReq(t, payload)
			if string(writeData) != want {
				t.Errorf("call writeData = %x, want %x", writeData, []byte(want))
			}
			return &fakeResp{payload: readDataPayload([]byte{
				4, 0, 0, 0, 9, 0, 0, 0, 0, 0, 0, 0})}
		}
		return nil
	})
	type namedIn struct {
		A myInt32
	}
	type namedOut struct {
		Ret myInt32
	}
	in := namedIn{A: 9}
	var out namedOut
	if err := c.InvokeRpc("MAIN.calc", "Sum", &in, &out); err != nil {
		t.Fatalf("InvokeRpc: %v", err)
	}
	if out.Ret != myInt32(9) {
		t.Errorf("Ret = %v, want myInt32(9)", out.Ret)
	}
}

// u32Bytes builds a little-endian u32.
func u32Bytes(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

// blobIn carries one BIGTYPE argument.
type blobIn struct {
	Data []byte
}

// blobOut carries one BIGTYPE output.
type blobOut struct {
	Data []byte
}

// TestInvokeRpcBigTypeInOut covers BIGTYPE fields on
// both the IN and OUT sides (slice form).
func TestInvokeRpcBigTypeInOut(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.VOID, 0,
				[]testParamInfo{{symbol.BIGTYPE, 4}},
				[]testParamInfo{{symbol.BIGTYPE, 4}}))}
		case ads.CmdReadWrite:
			_, _, _, _, writeData := parseReadWriteReq(t, payload)
			want := "MAIN.blob\x00Echo\x00"
			want += string([]byte{1, 0, 0, 0})             // one argument
			want += string([]byte{4, 0, 0, 0, 1, 2, 3, 4}) // len + raw
			if string(writeData) != want {
				t.Errorf("call writeData = %x, want %x", writeData, []byte(want))
			}
			// {retLen=0, outCount=1, len=4, 09 08 07 06}
			return &fakeResp{payload: readDataPayload([]byte{
				0, 0, 0, 0, 1, 0, 0, 0, 4, 0, 0, 0, 9, 8, 7, 6})}
		}
		return nil
	})

	in := blobIn{Data: []byte{1, 2, 3, 4}}
	var out blobOut
	if err := c.InvokeRpc("MAIN.blob", "Echo", &in, &out); err != nil {
		t.Fatalf("InvokeRpc: %v", err)
	}
	if string(out.Data) != string([]byte{9, 8, 7, 6}) {
		t.Errorf("Data = %x, want 09080706", out.Data)
	}
}

// TestInvokeRpcBigTypeArray covers the [N]byte OUT
// form of a BIGTYPE field.
func TestInvokeRpcBigTypeArray(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.VOID, 0, nil,
				[]testParamInfo{{symbol.BIGTYPE, 4}}))}
		case ads.CmdReadWrite:
			return &fakeResp{payload: readDataPayload([]byte{
				0, 0, 0, 0, 1, 0, 0, 0, 4, 0, 0, 0, 5, 6, 7, 8})}
		}
		return nil
	})
	type arrOut struct {
		Data [4]byte
	}
	var out arrOut
	if err := c.InvokeRpc("MAIN.blob", "Echo", nil, &out); err != nil {
		t.Fatalf("InvokeRpc: %v", err)
	}
	if out.Data != [4]byte{5, 6, 7, 8} {
		t.Errorf("Data = %v, want [5 6 7 8]", out.Data)
	}
}

// TestInvokeRpcBigTypeSegmentErrors covers short and
// truncated BIGTYPE OUT segments.
func TestInvokeRpcBigTypeSegmentErrors(t *testing.T) {
	// The segment carries 2 of the declared 4 bytes:
	// the [4]byte field rejects the short value.
	short := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.VOID, 0, nil,
				[]testParamInfo{{symbol.BIGTYPE, 4}}))}
		case ads.CmdReadWrite:
			return &fakeResp{payload: readDataPayload([]byte{
				0, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 5, 6})}
		}
		return nil
	})
	type arrOut struct {
		Data [4]byte
	}
	var out arrOut
	err := short.InvokeRpc("MAIN.blob", "Echo", nil, &out)
	if err == nil {
		t.Fatal("short BIGTYPE segment: want error")
	}
	if !strings.Contains(err.Error(), "output 0") {
		t.Errorf("err = %v, want output 0 context", err)
	}

	// The segment header claims 4 bytes but the
	// response ends after 2: the take fails.
	trunc := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.VOID, 0, nil,
				[]testParamInfo{{symbol.BIGTYPE, 4}}))}
		case ads.CmdReadWrite:
			return &fakeResp{payload: readDataPayload([]byte{
				0, 0, 0, 0, 1, 0, 0, 0, 4, 0, 0, 0, 5, 6})}
		}
		return nil
	})
	var out2 arrOut
	err = trunc.InvokeRpc("MAIN.blob", "Echo", nil, &out2)
	if err == nil {
		t.Fatal("truncated BIGTYPE segment: want error")
	}
	if !strings.Contains(err.Error(), "output 0") {
		t.Errorf("err = %v, want output 0 context", err)
	}
}

// TestInvokeRpcOutCountMismatch covers a response
// whose OUT count disagrees with the declaration.
func TestInvokeRpcOutCountMismatch(t *testing.T) {
	c := rpcTestClient(t, func(hdr ads.Header, payload []byte) *fakeResp {
		switch hdr.CmdId {
		case ads.CmdRead:
			return &fakeResp{payload: readDataPayload(rpcInfoData(
				symbol.VOID, 0, nil,
				[]testParamInfo{{symbol.WORD, 2}}))}
		case ads.CmdReadWrite:
			// outCount=0 but one OUT is declared.
			return &fakeResp{payload: readDataPayload([]byte{
				0, 0, 0, 0, 0, 0, 0, 0})}
		}
		return nil
	})
	type wordOut struct {
		Ret uint16
	}
	var out wordOut
	err := c.InvokeRpc("MAIN.calc", "GetWord", nil, &out)
	if err == nil {
		t.Fatal("OUT count mismatch: want error")
	}
	if !strings.Contains(err.Error(), "server sent 0") {
		t.Errorf("err = %v, want the count mismatch", err)
	}
}
