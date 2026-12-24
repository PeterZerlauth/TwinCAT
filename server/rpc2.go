package server

import (
	"fmt"
	"reflect"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// RegisterRpc2 registers fn as an RPC method on the server — the public,
// type-safe way to expose a method (it replaces the old manual declaration
// structs, which are now an implementation detail). It reflects over fn's
// signature: every parameter becomes a required VAR_INPUT argument and the
// single (or absent) return value becomes the method's return value. Go
// types map to ADS data types automatically:
//
//	bool → DTBool, int8 → DTSInt, int16 → DTInt, int32 → DTDInt,
//	int64 → DTLInt, uint8 → DTByte, uint16 → DTWord, uint32 → DTDWord,
//	uint64 → DTLWord, float32 → DTReal, float64 → DTLReal
//
// Named types with these underlying kinds work too. A handler without a
// return value registers a void (DTVoid) method. Anything else — string,
// slices, structs, pointers, the platform-sized int/uint, multiple return
// values — is rejected with a descriptive error at registration time, so a
// bad handler fails at startup, not at call time. (string is not supported:
// Go strings carry neither the STRING/WSTRING buffer size the wire needs nor
// the 8-vs-16-bit choice; declare those through the internal declaration.)
//
// The symbol path must exist in the server's symbol table, exactly like a
// real PLC method call resolves its object first. Example:
//
//	server.RegisterRpc2(s, "MAIN.calc", "Sum",
//		func(a, b int32) int32 { return a + b })
//
// Clients call the method with client.InvokeRpcMethod. Register before the
// server serves, like the symbol table; the method table is not meant to
// change while requests are in flight.
func RegisterRpc2(s *Server, symbolPath, methodName string, fn any) error {
	if fn == nil {
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("register rpc %s.%s: nil handler", symbolPath, methodName))
	}
	fv := reflect.ValueOf(fn)
	ft := fv.Type()
	if ft.Kind() != reflect.Func {
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("register rpc %s.%s: handler is %s, want a function",
				symbolPath, methodName, ft))
	}
	if ft.IsVariadic() {
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("register rpc %s.%s: variadic handlers are not supported",
				symbolPath, methodName))
	}
	m := rpcMethod{SymbolPath: symbolPath, MethodName: methodName}
	for i := 0; i < ft.NumIn(); i++ {
		dt, ok := goTypeToRpcDT(ft.In(i))
		if !ok {
			return symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("register rpc %s.%s: input %d: unsupported Go type %s "+
					"(supported: bool, int8/16/32/64, uint8/16/32/64, float32/64; "+
					"string needs an explicit ADS buffer size and is not supported)",
					symbolPath, methodName, i, ft.In(i)))
		}
		m.In = append(m.In, rpcParam{Name: fmt.Sprintf("in%d", i), DataType: dt})
	}
	switch ft.NumOut() {
	case 0:
		m.Ret = rpcParam{DataType: ads.DTVoid}
	case 1:
		dt, ok := goTypeToRpcDT(ft.Out(0))
		if !ok {
			return symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("register rpc %s.%s: return: unsupported Go type %s "+
					"(supported: bool, int8/16/32/64, uint8/16/32/64, float32/64)",
					symbolPath, methodName, ft.Out(0)))
		}
		m.Ret = rpcParam{DataType: dt}
	default:
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("register rpc %s.%s: %d return values, want 0 or 1",
				symbolPath, methodName, ft.NumOut()))
	}
	m.Invoke = func(in []any) (any, []any, error) {
		argv := make([]reflect.Value, len(in))
		for i, v := range in {
			av := reflect.ValueOf(v)
			if av.Type() != ft.In(i) {
				if !av.Type().ConvertibleTo(ft.In(i)) {
					return nil, nil, fmt.Errorf(
						"rpc2: argument %d: %s is not convertible to %s",
						i, av.Type(), ft.In(i))
				}
				av = av.Convert(ft.In(i))
			}
			argv[i] = av
		}
		out := fv.Call(argv)
		if len(out) == 0 {
			return nil, nil, nil
		}
		// Normalise the return to the codec's base Go type for the declared
		// data type, so named return types encode cleanly (the conversion is
		// same-kind, so it never truncates).
		rv := out[0]
		if bt := rpcBaseGoType(m.Ret.DataType); bt != nil && rv.Type() != bt {
			rv = rv.Convert(bt)
		}
		return rv.Interface(), nil, nil
	}
	return s.registerRpcMethod(m)
}

// goTypeToRpcDT maps a Go type to the ADS data type its wire image uses.
// Only fixed-size types map: the variable-size ones (STRING/WSTRING/
// BIGTYPE) need a buffer size a bare Go type cannot carry, and the
// platform-sized int/uint are rejected in favour of the explicit-width
// types (their width varies by platform, so the ADS size would not be
// stable). Named types with a supported underlying kind map like their base.
func goTypeToRpcDT(t reflect.Type) (uint32, bool) {
	switch t.Kind() {
	case reflect.Bool:
		return ads.DTBool, true
	case reflect.Int8:
		return ads.DTSInt, true
	case reflect.Int16:
		return ads.DTInt, true
	case reflect.Int32:
		return ads.DTDInt, true
	case reflect.Int64:
		return ads.DTLInt, true
	case reflect.Uint8:
		return ads.DTByte, true
	case reflect.Uint16:
		return ads.DTWord, true
	case reflect.Uint32:
		return ads.DTDWord, true
	case reflect.Uint64:
		return ads.DTLWord, true
	case reflect.Float32:
		return ads.DTReal, true
	case reflect.Float64:
		return ads.DTLReal, true
	}
	return 0, false
}

// rpcBaseGoType returns the base Go type the ads codec uses for a data
// type's values — the type ads.RpcEncodeParam's assertions expect — or nil
// for types without a fixed wire image.
func rpcBaseGoType(dt uint32) reflect.Type {
	switch dt {
	case ads.DTBool:
		return reflect.TypeOf(false)
	case ads.DTSInt:
		return reflect.TypeOf(int8(0))
	case ads.DTInt:
		return reflect.TypeOf(int16(0))
	case ads.DTDInt:
		return reflect.TypeOf(int32(0))
	case ads.DTLInt:
		return reflect.TypeOf(int64(0))
	case ads.DTByte:
		return reflect.TypeOf(uint8(0))
	case ads.DTWord:
		return reflect.TypeOf(uint16(0))
	case ads.DTDWord:
		return reflect.TypeOf(uint32(0))
	case ads.DTLWord:
		return reflect.TypeOf(uint64(0))
	case ads.DTReal:
		return reflect.TypeOf(float32(0))
	case ads.DTLReal:
		return reflect.TypeOf(float64(0))
	}
	return nil
}
