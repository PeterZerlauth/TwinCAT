package server

import (
	"errors"
	"fmt"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// rpcTestServer returns testServer plus the BIGTYPE symbol MAIN.calc the
// RPC tests attach their methods to (a real runtime resolves the symbol
// path first, so the table entry is the object's stand-in).
func rpcTestServer(t *testing.T) *Server {
	t.Helper()
	s := testServer(t)
	if _, err := s.Table().Add("MAIN.calc", ads.DTBigType, make([]byte, 8), true); err != nil {
		t.Fatalf("Add MAIN.calc: %v", err)
	}
	return s
}

// rpcCallData builds a 0xF00D write data block: NUL-terminated symbol path,
// NUL-terminated method name, u32 argument count, then per argument a u32
// length and the encoded bytes.
func rpcCallData(path, method string, args ...[]byte) []byte {
	var b []byte
	b = append(b, path...)
	b = append(b, 0)
	b = append(b, method...)
	b = append(b, 0)
	b = appendU32(b, uint32(len(args)))
	for _, a := range args {
		b = appendU32(b, uint32(len(a)))
		b = append(b, a...)
	}
	return b
}

// rpcResult reads the Result code of a READ/READ_WRITE response payload.
func rpcResult(t *testing.T, resp []byte) uint32 {
	t.Helper()
	if len(resp) < 4 {
		t.Fatalf("response too short: %x", resp)
	}
	return u32At(resp, 0)
}

// rpcRespData extracts the read data of a successful READ_WRITE response
// ({Result=0, ReadLength, data}).
func rpcRespData(t *testing.T, resp []byte) []byte {
	t.Helper()
	if code := rpcResult(t, resp); code != 0 {
		t.Fatalf("result = 0x%X, want 0", code)
	}
	n := u32At(resp, 4)
	if int(n) != len(resp)-8 {
		t.Fatalf("ReadLength = %d, data carries %d bytes", n, len(resp)-8)
	}
	return resp[8:]
}

func TestRegisterRpcMethodValidation(t *testing.T) {
	s := rpcTestServer(t)
	ok := RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "M",
		Ret:        RpcParam{DataType: ads.DTDInt},
		Invoke:     func(in []any) (any, []any, error) { return int32(0), nil, nil },
	}
	cases := []struct {
		name string
		m    RpcMethod
		code uint32
	}{
		{"empty path", func() RpcMethod { m := ok; m.SymbolPath = ""; return m }(), ads.ErrDeviceInvalidParam.Code},
		{"empty method", func() RpcMethod { m := ok; m.MethodName = ""; return m }(), ads.ErrDeviceInvalidParam.Code},
		{"nil invoke", func() RpcMethod { m := ok; m.Invoke = nil; return m }(), ads.ErrDeviceInvalidParam.Code},
		{"missing symbol", func() RpcMethod { m := ok; m.SymbolPath = "MAIN.nope"; return m }(), ads.ErrSymbolNotFound.Code},
		{"void input", func() RpcMethod {
			m := ok
			m.In = []RpcParam{{Name: "x", DataType: ads.DTVoid}}
			return m
		}(), ads.ErrDeviceInvalidParam.Code},
		{"string without size", func() RpcMethod {
			m := ok
			m.In = []RpcParam{{Name: "s", DataType: ads.DTString, Size: 0}}
			return m
		}(), ads.ErrDeviceInvalidParam.Code},
		{"wstring odd size", func() RpcMethod {
			m := ok
			m.In = []RpcParam{{Name: "s", DataType: ads.DTWString, Size: 7}}
			return m
		}(), ads.ErrDeviceInvalidParam.Code},
		{"fixed size mismatch", func() RpcMethod {
			m := ok
			m.In = []RpcParam{{Name: "x", DataType: ads.DTDInt, Size: 8}}
			return m
		}(), ads.ErrDeviceInvalidParam.Code},
		{"unsupported type", func() RpcMethod {
			m := ok
			m.In = []RpcParam{{Name: "x", DataType: 0x77}}
			return m
		}(), ads.ErrDeviceInvalidParam.Code},
	}
	for _, c := range cases {
		err := s.RegisterRpcMethod(c.m)
		var ae *ads.Error
		if !errors.As(err, &ae) || ae.Code != c.code {
			t.Errorf("%s: error = %v, want code 0x%X", c.name, err, c.code)
		}
	}
	// A valid registration succeeds; a duplicate is rejected.
	if err := s.RegisterRpcMethod(ok); err != nil {
		t.Fatalf("first register: %v", err)
	}
	err := s.RegisterRpcMethod(ok)
	var ae *ads.Error
	if !errors.As(err, &ae) || ae.Code != ads.ErrDeviceExists.Code {
		t.Errorf("duplicate: error = %v, want ErrDeviceExists", err)
	}
}

func TestRpcCallSum(t *testing.T) {
	s := rpcTestServer(t)
	if err := s.RegisterRpcMethod(RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Sum",
		In: []RpcParam{
			{Name: "a", DataType: ads.DTDInt},
			{Name: "b", DataType: ads.DTDInt},
		},
		Ret: RpcParam{DataType: ads.DTDInt},
		Invoke: func(in []any) (any, []any, error) {
			a, b := in[0].(int32), in[1].(int32)
			return a + b, nil, nil
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	argA, _ := ads.RpcEncodeParam(ads.DTDInt, 0, int32(3))
	argB, _ := ads.RpcEncodeParam(ads.DTDInt, 0, int32(4))
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRpcCall, 0, 1<<16, rpcCallData("MAIN.calc", "Sum", argA, argB)...))

	data := rpcRespData(t, resp)
	// {retLen=4, 7 LE, outCount=0}
	if len(data) != 12 {
		t.Fatalf("response data = %x, want 12 bytes", data)
	}
	if n := u32At(data, 0); n != 4 {
		t.Errorf("retLen = %d, want 4", n)
	}
	if v := int32(u32At(data, 4)); v != 7 {
		t.Errorf("return = %d, want 7", v)
	}
	if n := u32At(data, 8); n != 0 {
		t.Errorf("outCount = %d, want 0", n)
	}
}

func TestRpcCallStringsBigTypeOuts(t *testing.T) {
	s := rpcTestServer(t)
	if err := s.RegisterRpcMethod(RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Format",
		In: []RpcParam{
			{Name: "label", DataType: ads.DTString, Size: 8},
			{Name: "data", DataType: ads.DTBigType, Size: 4},
		},
		Ret: RpcParam{DataType: ads.DTWString, Size: 16},
		Out: []RpcParam{
			{Name: "count", DataType: ads.DTWord},
			{Name: "flag", DataType: ads.DTBool},
		},
		Invoke: func(in []any) (any, []any, error) {
			label, ok1 := in[0].(string)
			data, ok2 := in[1].([]byte)
			if !ok1 || !ok2 {
				return nil, nil, fmt.Errorf("unexpected arg types %T %T", in[0], in[1])
			}
			sum := 0
			for _, b := range data {
				sum += int(b)
			}
			return fmt.Sprintf("%s=%d", label, sum), []any{uint16(sum), sum > 10}, nil
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	argLabel, _ := ads.RpcEncodeParam(ads.DTString, 8, "ab")
	argData, _ := ads.RpcEncodeParam(ads.DTBigType, 4, []byte{1, 2, 3, 4})
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRpcCall, 0, 1<<16, rpcCallData("MAIN.calc", "Format", argLabel, argData)...))

	data := rpcRespData(t, resp)
	// {retLen=16, WSTRING "ab=10" buffer, outCount=2,
	//  (4, u16 sum), (4, bool false — sum 10 is not > 10)}
	if len(data) != 4+16+4+(4+2)+(4+1) {
		t.Fatalf("response data = %x, want %d bytes", data, 4+16+4+(4+2)+(4+1))
	}
	if n := u32At(data, 0); n != 16 {
		t.Fatalf("retLen = %d, want 16", n)
	}
	ret, err := ads.RpcDecodeParam(ads.DTWString, data[4:20])
	if err != nil {
		t.Fatalf("decode ret: %v", err)
	}
	if ret != "ab=10" {
		t.Errorf("return = %q, want %q", ret, "ab=10")
	}
	if n := u32At(data, 20); n != 2 {
		t.Fatalf("outCount = %d, want 2", n)
	}
	if n := u32At(data, 24); n != 2 {
		t.Fatalf("out0 length = %d, want 2", n)
	}
	out0, err := ads.RpcDecodeParam(ads.DTWord, data[28:30])
	if err != nil {
		t.Fatalf("decode out0: %v", err)
	}
	if out0 != uint16(10) {
		t.Errorf("out0 = %v, want 10", out0)
	}
	if n := u32At(data, 30); n != 1 {
		t.Fatalf("out1 length = %d, want 1", n)
	}
	out1, err := ads.RpcDecodeParam(ads.DTBool, data[34:35])
	if err != nil {
		t.Fatalf("decode out1: %v", err)
	}
	if out1 != false {
		t.Errorf("out1 = %v, want false (sum 10 is not > 10)", out1)
	}
}

func TestRpcCallVoidReturn(t *testing.T) {
	s := rpcTestServer(t)
	called := false
	if err := s.RegisterRpcMethod(RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Ping",
		Ret:        RpcParam{DataType: ads.DTVoid},
		Invoke: func(in []any) (any, []any, error) {
			called = true
			return nil, nil, nil
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRpcCall, 0, 1<<16, rpcCallData("MAIN.calc", "Ping")...))
	data := rpcRespData(t, resp)
	// {retLen=0, outCount=0}
	if len(data) != 8 {
		t.Fatalf("response data = %x, want 8 bytes", data)
	}
	if u32At(data, 0) != 0 || u32At(data, 4) != 0 {
		t.Errorf("response data = %x, want zero return and zero OUT count", data)
	}
	if !called {
		t.Errorf("method was not invoked")
	}
}

func TestRpcCallErrors(t *testing.T) {
	s := rpcTestServer(t)
	if err := s.RegisterRpcMethod(RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Sum",
		In:         []RpcParam{{Name: "a", DataType: ads.DTDInt}, {Name: "b", DataType: ads.DTDInt}},
		Ret:        RpcParam{DataType: ads.DTDInt},
		Invoke:     func(in []any) (any, []any, error) { return int32(0), nil, nil },
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	arg, _ := ads.RpcEncodeParam(ads.DTDInt, 0, int32(1))
	// A write data block cut into the middle of an argument value: the
	// declared argument length no longer fits the payload.
	truncArg := rpcCallData("MAIN.calc", "Sum", arg)
	truncArg = truncArg[:len(truncArg)-3]

	cases := []struct {
		name    string
		payload []byte
		readSz  uint32
		code    uint32
	}{
		{"unknown method", rwPayload(ads.IGrpRpcCall, 0, 1<<16, rpcCallData("MAIN.calc", "Nope", arg)...), 1 << 16, ads.ErrSymbolNotFound.Code},
		{"unknown symbol", rwPayload(ads.IGrpRpcCall, 0, 1<<16, rpcCallData("MAIN.nope", "Sum", arg)...), 1 << 16, ads.ErrSymbolNotFound.Code},
		{"arg count mismatch", rwPayload(ads.IGrpRpcCall, 0, 1<<16, rpcCallData("MAIN.calc", "Sum", arg)...), 1 << 16, ads.ErrDeviceInvalidParam.Code},
		{"truncated argument", rwPayload(ads.IGrpRpcCall, 0, 1<<16, truncArg...), 1 << 16, ads.ErrDeviceInvalidParam.Code},
		{"missing NUL", rwPayload(ads.IGrpRpcCall, 0, 1<<16, []byte("MAIN.calc")...), 1 << 16, ads.ErrDeviceSyntax.Code},
		{"read size too small", rwPayload(ads.IGrpRpcCall, 0, 4, rpcCallData("MAIN.calc", "Sum", arg, arg)...), 4, ads.ErrInvalidSize.Code},
	}
	for _, c := range cases {
		_, resp := call(t, s, ads.CmdReadWrite, c.payload)
		if code := rpcResult(t, resp); code != c.code {
			t.Errorf("%s: result = 0x%X, want 0x%X", c.name, code, c.code)
		}
		if len(resp) != 8 {
			t.Errorf("%s: error payload = %x, want the 8-byte read-error shape", c.name, resp)
		}
	}
}

func TestRpcCallMethodErrorPropagation(t *testing.T) {
	s := rpcTestServer(t)
	if err := s.RegisterRpcMethod(RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Boom",
		Ret:        RpcParam{DataType: ads.DTVoid},
		Invoke:     func(in []any) (any, []any, error) { return nil, nil, errors.New("boom") },
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRpcCall, 0, 1<<16, rpcCallData("MAIN.calc", "Boom")...))
	if code := rpcResult(t, resp); code != ads.ErrDeviceError.Code {
		t.Errorf("plain error: result = 0x%X, want ErrDeviceError", code)
	}

	// An *ads.Error from the method carries its own code.
	if err := s.RegisterRpcMethod(RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Busy",
		Ret:        RpcParam{DataType: ads.DTVoid},
		Invoke: func(in []any) (any, []any, error) {
			return nil, nil, &ads.Error{Code: ads.ErrDeviceBusy.Code}
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	_, resp = call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRpcCall, 0, 1<<16, rpcCallData("MAIN.calc", "Busy")...))
	if code := rpcResult(t, resp); code != ads.ErrDeviceBusy.Code {
		t.Errorf("ads.Error: result = 0x%X, want ErrDeviceBusy", code)
	}
}

func TestRpcCallOutCountMismatch(t *testing.T) {
	s := rpcTestServer(t)
	if err := s.RegisterRpcMethod(RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Two",
		Ret:        RpcParam{DataType: ads.DTVoid},
		Out:        []RpcParam{{Name: "a", DataType: ads.DTWord}, {Name: "b", DataType: ads.DTWord}},
		Invoke:     func(in []any) (any, []any, error) { return nil, []any{uint16(1)}, nil },
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRpcCall, 0, 1<<16, rpcCallData("MAIN.calc", "Two")...))
	if code := rpcResult(t, resp); code != ads.ErrDeviceError.Code {
		t.Errorf("result = 0x%X, want ErrDeviceError (OUT count mismatch)", code)
	}
}

func TestRpcMethodInfo(t *testing.T) {
	s := rpcTestServer(t)
	if err := s.RegisterRpcMethod(RpcMethod{
		SymbolPath: "MAIN.calc",
		MethodName: "Sum",
		In: []RpcParam{
			{Name: "a", DataType: ads.DTDInt},
			{Name: "b", DataType: ads.DTDInt},
		},
		Ret: RpcParam{DataType: ads.DTDInt},
		Invoke: func(in []any) (any, []any, error) {
			return in[0].(int32) + in[1].(int32), nil, nil
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	tail := append([]byte("MAIN.calc"), 0)
	tail = append(tail, []byte("Sum")...)
	tail = append(tail, 0)
	_, resp := call(t, s, ads.CmdRead, readPayload(ads.IGrpRpcMethodInfo, 0, 1<<16, tail...))

	data := rpcRespData(t, resp)
	// {retDT, retSize, inCount=2, (DTInt,4), (DTInt,4), outCount=0}
	want := []byte{}
	want = appendU32(want, ads.DTDInt)
	want = appendU32(want, 4)
	want = appendU32(want, 2)
	want = appendU32(want, ads.DTDInt)
	want = appendU32(want, 4)
	want = appendU32(want, ads.DTDInt)
	want = appendU32(want, 4)
	want = appendU32(want, 0)
	if len(data) != len(want) {
		t.Fatalf("info = %x, want %x", data, want)
	}
	for i := range want {
		if data[i] != want[i] {
			t.Fatalf("info = %x, want %x", data, want)
		}
	}

	// Unknown method and malformed payloads.
	badTail := append([]byte("MAIN.calc"), 0)
	badTail = append(badTail, []byte("Nope")...)
	badTail = append(badTail, 0)
	_, resp = call(t, s, ads.CmdRead, readPayload(ads.IGrpRpcMethodInfo, 0, 1<<16, badTail...))
	if code := rpcResult(t, resp); code != ads.ErrSymbolNotFound.Code {
		t.Errorf("unknown method: result = 0x%X, want ErrSymbolNotFound", code)
	}
	_, resp = call(t, s, ads.CmdRead, readPayload(ads.IGrpRpcMethodInfo, 0, 1<<16, []byte("MAIN.calc")...))
	if code := rpcResult(t, resp); code != ads.ErrDeviceSyntax.Code {
		t.Errorf("missing NUL: result = 0x%X, want ErrDeviceSyntax", code)
	}
	_, resp = call(t, s, ads.CmdRead, readPayload(ads.IGrpRpcMethodInfo, 0, 1<<16, []byte{0}...))
	if code := rpcResult(t, resp); code != ads.ErrDeviceInvalidParam.Code {
		t.Errorf("empty name: result = 0x%X, want ErrDeviceInvalidParam", code)
	}
}
