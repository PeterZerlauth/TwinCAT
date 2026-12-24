package server

import (
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// RegisterRpc2 tests: the public reflection-based registration. They drive
// the same wire path as the internal-API tests (rpcCallData + 0xF00D), so
// the generic handler, the type mapping and the codec are all exercised.

// rpc2Call invokes a registered method over the wire and returns the
// response read data (the {retLen, ret, outCount, outs...} block).
func rpc2Call(t *testing.T, s *Server, path, method string, args ...[]byte) []byte {
	t.Helper()
	_, resp := call(t, s, ads.CmdReadWrite,
		rwPayload(ads.IGrpRpcCall, 0, 1<<16, rpcCallData(path, method, args...)...))
	return rpcRespData(t, resp)
}

func TestRegisterRpc2Sum(t *testing.T) {
	s := rpcTestServer(t)
	if err := RegisterRpc2(s, "MAIN.calc", "Sum",
		func(a, b int32) int32 { return a + b }); err != nil {
		t.Fatalf("register: %v", err)
	}
	a, _ := ads.RpcEncodeParam(ads.DTDInt, 0, int32(3))
	b, _ := ads.RpcEncodeParam(ads.DTDInt, 0, int32(4))
	data := rpc2Call(t, s, "MAIN.calc", "Sum", a, b)
	// {retLen=4, int32 7, outCount=0}
	if u32At(data, 0) != 4 {
		t.Fatalf("retLen = %d, want 4", u32At(data, 0))
	}
	if v := int32(data[4]) | int32(data[5])<<8 | int32(data[6])<<16 | int32(data[7])<<24; v != 7 {
		t.Errorf("return = %d, want 7", v)
	}
	if u32At(data, 8) != 0 {
		t.Errorf("outCount = %d, want 0", u32At(data, 8))
	}
}

func TestRegisterRpc2ZeroArgs(t *testing.T) {
	s := rpcTestServer(t)
	if err := RegisterRpc2(s, "MAIN.calc", "Answer",
		func() int32 { return 42 }); err != nil {
		t.Fatalf("register: %v", err)
	}
	data := rpc2Call(t, s, "MAIN.calc", "Answer")
	if u32At(data, 0) != 4 || u32At(data, 4) != 42 {
		t.Errorf("data = %v, want {4, 42}", data[:8])
	}
}

func TestRegisterRpc2Void(t *testing.T) {
	s := rpcTestServer(t)
	if err := RegisterRpc2(s, "MAIN.calc", "Touch",
		func(a int32) {}); err != nil {
		t.Fatalf("register: %v", err)
	}
	a, _ := ads.RpcEncodeParam(ads.DTDInt, 0, int32(1))
	data := rpc2Call(t, s, "MAIN.calc", "Touch", a)
	// {retLen=0, outCount=0} — a void method carries no return bytes.
	if len(data) != 8 || u32At(data, 0) != 0 || u32At(data, 4) != 0 {
		t.Errorf("data = %v, want {0, 0}", data)
	}
}

func TestRegisterRpc2TypeMapping(t *testing.T) {
	s := rpcTestServer(t)
	// One method per supported input type, all returning float64: the wire
	// declarations must carry the mapped ADS data types.
	if err := RegisterRpc2(s, "MAIN.calc", "Mix",
		func(b bool, i8 int8, i16 int16, i32 int32, i64 int64,
			u8 uint8, u16 uint16, u32 uint32, u64 uint64,
			f32 float32, f64 float64) float64 {
			return f64
		}); err != nil {
		t.Fatalf("register: %v", err)
	}
	m := s.lookupRpcMethod("MAIN.calc", "Mix")
	if m == nil {
		t.Fatal("method not registered")
	}
	want := []uint32{
		ads.DTBool, ads.DTSInt, ads.DTInt, ads.DTDInt, ads.DTLInt,
		ads.DTByte, ads.DTWord, ads.DTDWord, ads.DTLWord,
		ads.DTReal, ads.DTLReal,
	}
	if len(m.In) != len(want) {
		t.Fatalf("declared %d inputs, want %d", len(m.In), len(want))
	}
	for i, dt := range want {
		if m.In[i].DataType != dt {
			t.Errorf("input %d: DataType = 0x%X, want 0x%X", i, m.In[i].DataType, dt)
		}
	}
	if m.Ret.DataType != ads.DTLReal {
		t.Errorf("Ret.DataType = 0x%X, want 0x%X (DTLReal)", m.Ret.DataType, ads.DTLReal)
	}
	// A full round trip through the wire with every argument encoded per
	// its mapped type: the decode side must agree with the declarations.
	enc := func(dt uint32, v any) []byte {
		b, err := ads.RpcEncodeParam(dt, 0, v)
		if err != nil {
			t.Fatalf("encode 0x%X: %v", dt, err)
		}
		return b
	}
	args := []any{true, int8(-8), int16(-16), int32(-32), int64(-64),
		uint8(8), uint16(16), uint32(32), uint64(64), float32(1.5), 2.5}
	wire := make([][]byte, len(args))
	for i, dt := range want {
		wire[i] = enc(dt, args[i])
	}
	data := rpc2Call(t, s, "MAIN.calc", "Mix", wire...)
	if u32At(data, 0) != 8 {
		t.Fatalf("retLen = %d, want 8", u32At(data, 0))
	}
	// 2.5 as float64 bits, little-endian, at data[4:12] (data carries
	// {retLen, ret bytes, outCount, outs...}).
	const wantBits = 0x4004000000000000
	got := uint64(data[4]) | uint64(data[5])<<8 | uint64(data[6])<<16 | uint64(data[7])<<24 |
		uint64(data[8])<<32 | uint64(data[9])<<40 | uint64(data[10])<<48 | uint64(data[11])<<56
	if got != wantBits {
		t.Errorf("return bits = 0x%X, want 0x%X (2.5)", got, wantBits)
	}
}

// myDInt is a named int32: RegisterRpc2 must map it like its base and the
// shim must convert between the codec's base type and the named one.
type myDInt int32

func TestRegisterRpc2NamedTypes(t *testing.T) {
	s := rpcTestServer(t)
	if err := RegisterRpc2(s, "MAIN.calc", "Double",
		func(a myDInt) myDInt { return a * 2 }); err != nil {
		t.Fatalf("register: %v", err)
	}
	m := s.lookupRpcMethod("MAIN.calc", "Double")
	if m == nil || m.In[0].DataType != ads.DTDInt || m.Ret.DataType != ads.DTDInt {
		t.Fatalf("named type not mapped to DTDInt: %+v", m)
	}
	a, _ := ads.RpcEncodeParam(ads.DTDInt, 0, int32(21))
	data := rpc2Call(t, s, "MAIN.calc", "Double", a)
	if u32At(data, 0) != 4 || u32At(data, 4) != 42 {
		t.Errorf("data = %v, want {4, 42}", data[:8])
	}
}

func TestRegisterRpc2Errors(t *testing.T) {
	s := rpcTestServer(t)
	cases := []struct {
		name string
		path string
		fn   any
		code uint32
	}{
		{"nil handler", "MAIN.calc", nil, ads.ErrDeviceInvalidParam.Code},
		{"not a function", "MAIN.calc", 42, ads.ErrDeviceInvalidParam.Code},
		{"variadic", "MAIN.calc", func(a ...int32) int32 { return a[0] }, ads.ErrDeviceInvalidParam.Code},
		{"string input", "MAIN.calc", func(s string) int32 { _ = s; return 0 }, ads.ErrDeviceInvalidParam.Code},
		{"string return", "MAIN.calc", func() string { return "" }, ads.ErrDeviceInvalidParam.Code},
		{"platform int input", "MAIN.calc", func(a int) int32 { return int32(a) }, ads.ErrDeviceInvalidParam.Code},
		{"slice input", "MAIN.calc", func(a []byte) int32 { _ = a; return 0 }, ads.ErrDeviceInvalidParam.Code},
		{"struct return", "MAIN.calc", func() struct{ X int32 } { return struct{ X int32 }{} }, ads.ErrDeviceInvalidParam.Code},
		{"two returns", "MAIN.calc", func() (int32, int32) { return 0, 0 }, ads.ErrDeviceInvalidParam.Code},
		{"empty symbol path", "", func() int32 { return 0 }, ads.ErrDeviceInvalidParam.Code},
		{"unknown symbol", "MAIN.nope", func() int32 { return 0 }, ads.ErrSymbolNotFound.Code},
	}
	for _, c := range cases {
		err := RegisterRpc2(s, c.path, "Meth", c.fn)
		if err == nil {
			t.Errorf("%s: expected an error", c.name)
			continue
		}
		if code := errorCode(err); code != c.code {
			t.Errorf("%s: code = 0x%X, want 0x%X", c.name, code, c.code)
		}
	}
	// A valid handler with an empty method name: the name check fires.
	if err := RegisterRpc2(s, "MAIN.calc", "", func() int32 { return 0 }); err == nil {
		t.Errorf("empty method name: expected an error")
	}
	// Duplicate registration is rejected.
	if err := RegisterRpc2(s, "MAIN.calc", "Dup", func() int32 { return 1 }); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if err := RegisterRpc2(s, "MAIN.calc", "Dup", func() int32 { return 2 }); err == nil ||
		errorCode(err) != ads.ErrDeviceExists.Code {
		t.Errorf("duplicate: err = %v, want ErrDeviceExists", err)
	}
}
