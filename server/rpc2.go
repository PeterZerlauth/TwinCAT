package server

import (
	"encoding/binary"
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
// Named types with these underlying kinds work too. Fixed-size character
// arrays map to PLC strings: [N]byte → STRING(N-1) and [N]uint16 →
// WSTRING(N-1) — the array length is the whole NUL-terminated buffer, so it
// holds N-1 characters; inside the handler use plcstring.GetString /
// SetString on the array. A handler without a return value registers a void
// (DTVoid) method. Anything else — a bare string (no buffer size), slices,
// structs, pointers, the platform-sized int/uint, multiple return values —
// is rejected with a descriptive error at registration time, so a bad
// handler fails at startup, not at call time.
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
		p, ok := rpcParamForType(ft.In(i))
		if !ok {
			return symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("register rpc %s.%s: input %d: unsupported Go type %s "+
					"(supported: bool, int8/16/32/64, uint8/16/32/64, float32/64, "+
					"and fixed char arrays [N]byte / [N]uint16 for STRING / WSTRING; "+
					"a bare string has no buffer size and is not supported)",
					symbolPath, methodName, i, ft.In(i)))
		}
		p.Name = fmt.Sprintf("in%d", i)
		m.In = append(m.In, p)
	}
	switch ft.NumOut() {
	case 0:
		m.Ret = rpcParam{DataType: ads.DTVoid}
	case 1:
		p, ok := rpcParamForType(ft.Out(0))
		if !ok {
			return symError(ads.ErrDeviceInvalidParam.Code,
				fmt.Sprintf("register rpc %s.%s: return: unsupported Go type %s "+
					"(supported: bool, int8/16/32/64, uint8/16/32/64, float32/64, "+
					"and fixed char arrays [N]byte / [N]uint16)",
					symbolPath, methodName, ft.Out(0)))
		}
		m.Ret = p
	default:
		return symError(ads.ErrDeviceInvalidParam.Code,
			fmt.Sprintf("register rpc %s.%s: %d return values, want 0 or 1",
				symbolPath, methodName, ft.NumOut()))
	}
	m.Invoke = func(in []any) (any, []any, error) {
		argv := make([]reflect.Value, len(in))
		for i, v := range in {
			if isStringDT(m.In[i].DataType) {
				// The wire decoded this argument to a Go string; fill the
				// handler's fixed char-array parameter with it.
				av, err := stringToCharArray(v.(string), ft.In(i))
				if err != nil {
					return nil, nil, fmt.Errorf("rpc2: argument %d: %w", i, err)
				}
				argv[i] = av
				continue
			}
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
		rv := out[0]
		if isStringDT(m.Ret.DataType) {
			// The handler returned a fixed char array; extract the Go string
			// the wire codec re-encodes for the response.
			s, err := charArrayToString(rv)
			if err != nil {
				return nil, nil, fmt.Errorf("rpc2: return: %w", err)
			}
			return s, nil, nil
		}
		// Normalise the return to the codec's base Go type for the declared
		// data type, so named return types encode cleanly (the conversion is
		// same-kind, so it never truncates).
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

// rpcParamForType maps a Go type to its RPC parameter declaration. Fixed-size
// types map with Size 0 (the data type implies the wire size); fixed character
// arrays map to STRING/WSTRING with Size = the whole NUL-terminated buffer
// (the array's byte image), giving N-1 characters for an [N]byte / [N]uint16.
func rpcParamForType(t reflect.Type) (rpcParam, bool) {
	if t.Kind() == reflect.Array {
		dt, elemBytes, ok := charArrayDT(t)
		if !ok {
			return rpcParam{}, false
		}
		return rpcParam{DataType: dt, Size: t.Len() * elemBytes}, true
	}
	dt, ok := goTypeToRpcDT(t)
	if !ok {
		return rpcParam{}, false
	}
	return rpcParam{DataType: dt}, true
}

// charArrayDT reports the ADS string data type and per-element byte size for a
// fixed character array: [N]byte → STRING (1-byte elements), [N]uint16 →
// WSTRING (2-byte elements). Other element kinds are not char arrays.
func charArrayDT(t reflect.Type) (dt uint32, elemBytes int, ok bool) {
	switch t.Elem().Kind() {
	case reflect.Uint8:
		return ads.DTString, 1, true
	case reflect.Uint16:
		return ads.DTWString, 2, true
	}
	return 0, 0, false
}

// isStringDT reports whether a data type is a PLC string (STRING or WSTRING),
// whose wire values are Go strings rather than the fixed-size numeric types.
func isStringDT(dt uint32) bool {
	return dt == ads.DTString || dt == ads.DTWString
}

// stringToCharArray fills a fresh value of the handler's fixed char-array
// parameter type (a [N]byte or [N]uint16) with the decoded wire string s,
// encoding it into the array's whole NUL-terminated buffer.
func stringToCharArray(s string, t reflect.Type) (reflect.Value, error) {
	arr := reflect.New(t).Elem()
	n := arr.Len()
	switch t.Elem().Kind() {
	case reflect.Uint8:
		enc, err := ads.EncodePlcString(s, n)
		if err != nil {
			return reflect.Value{}, err
		}
		reflect.Copy(arr, reflect.ValueOf(enc))
	case reflect.Uint16:
		enc, err := ads.EncodePlcWString(s, 2*n)
		if err != nil {
			return reflect.Value{}, err
		}
		for j := 0; j < n; j++ {
			arr.Index(j).SetUint(uint64(binary.LittleEndian.Uint16(enc[2*j:])))
		}
	default:
		return reflect.Value{}, fmt.Errorf("%s is not a char array", t)
	}
	return arr, nil
}

// charArrayToString extracts the Go string from a handler-returned fixed char
// array (a [N]byte or [N]uint16) so the wire codec can re-encode it.
func charArrayToString(v reflect.Value) (string, error) {
	switch v.Type().Elem().Kind() {
	case reflect.Uint8:
		b := make([]byte, v.Len())
		reflect.Copy(reflect.ValueOf(b), v)
		return ads.DecodePlcString(b)
	case reflect.Uint16:
		n := v.Len()
		b := make([]byte, 2*n)
		for j := 0; j < n; j++ {
			binary.LittleEndian.PutUint16(b[2*j:], uint16(v.Index(j).Uint()))
		}
		return ads.DecodePlcWString(b)
	}
	return "", fmt.Errorf("%s is not a char array", v.Type())
}
