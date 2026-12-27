package server

import (
	"encoding/binary"
	"fmt"
	"reflect"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// RegisterRpc2 registers fn as an RPC method on the
// server, reflecting over fn's signature.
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
				sv, ok := v.(string)
				if !ok {
					return nil, nil, fmt.Errorf("rpc2: argument %d: want string, got %T", i, v)
				}
				av, err := stringToCharArray(sv, ft.In(i))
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
			// The handler returned a char array; extract the Go
			// string the wire codec re-encodes for the response.
			s, err := charArrayToString(rv)
			if err != nil {
				return nil, nil, fmt.Errorf("rpc2: return: %w", err)
			}
			return s, nil, nil
		}
		// Normalise the return to the codec's base Go type for
		// the declared data type; the conversion is same-kind.
		if bt := rpcBaseGoType(m.Ret.DataType); bt != nil && rv.Type() != bt {
			rv = rv.Convert(bt)
		}
		return rv.Interface(), nil, nil
	}
	return s.registerRpcMethod(m)
}

// goTypeToRpcDT maps a Go type to the ADS data type its
// wire image uses; only fixed-size types map.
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

// rpcBaseGoType returns the base Go type the ads codec
// uses for a data type's values, or nil if none.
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

// rpcParamForType maps a Go type to its RPC parameter
// declaration; char arrays carry the buffer Size.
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

// charArrayDT reports the ADS string data type and
// per-element byte size for a fixed character array.
func charArrayDT(t reflect.Type) (dt uint32, elemBytes int, ok bool) {
	switch t.Elem().Kind() {
	case reflect.Uint8:
		return ads.DTString, 1, true
	case reflect.Uint16:
		return ads.DTWString, 2, true
	}
	return 0, 0, false
}

// isStringDT reports whether the ADS data type is a PLC
// string (STRING or WSTRING).
func isStringDT(dt uint32) bool {
	return dt == ads.DTString || dt == ads.DTWString
}

// stringToCharArray converts a decoded wire Go string
// into the handler's fixed char-array parameter type.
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

// charArrayToString extracts the Go string from a
// handler-returned fixed char array.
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
