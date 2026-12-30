package client

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Struct-based RPC invocation: struct fields map
// positionally onto the declared parameters.

// rpcScalarTypes maps scalar DT codes to base types.
var rpcScalarTypes = map[uint32]reflect.Type{
	symbol.BOOL:  reflect.TypeOf(false),
	symbol.SINT:  reflect.TypeOf(int8(0)),
	symbol.INT:   reflect.TypeOf(int16(0)),
	symbol.DINT:  reflect.TypeOf(int32(0)),
	symbol.LINT:  reflect.TypeOf(int64(0)),
	symbol.BYTE:  reflect.TypeOf(uint8(0)),
	symbol.WORD:  reflect.TypeOf(uint16(0)),
	symbol.DWORD: reflect.TypeOf(uint32(0)),
	symbol.LWORD: reflect.TypeOf(uint64(0)),
	symbol.REAL:  reflect.TypeOf(float32(0)),
	symbol.LREAL: reflect.TypeOf(float64(0)),
}

// InvokeRpc calls the named method on the RPC object
// at symbolPath; struct fields map positionally.
//
// in and out are pointers to structs; pass nil (or a
// nil pointer) when a side has no parameters. The
// first out field receives the return value when the
// method declares one; the rest are the OUT params.
func (c *Client) InvokeRpc(symbolPath, methodName string, in, out any) error {
	if symbolPath == "" {
		return errors.New("client: InvokeRpc: empty symbol path")
	}
	if methodName == "" {
		return errors.New("client: InvokeRpc: empty method name")
	}
	inFields, err := rpcStructFields(in)
	if err != nil {
		return fmt.Errorf("client: InvokeRpc %s.%s: input: %w", symbolPath, methodName, err)
	}
	outFields, err := rpcStructFields(out)
	if err != nil {
		return fmt.Errorf("client: InvokeRpc %s.%s: output: %w", symbolPath, methodName, err)
	}
	key := rpcKey{path: symbolPath, method: methodName}
	info, err := c.rpcInfoFor(key)
	if err != nil {
		return err
	}
	if err := checkRpcArgs(info, inFields, outFields); err != nil {
		return fmt.Errorf("client: InvokeRpc %s.%s: %w", symbolPath, methodName, err)
	}
	if err := checkRpcOutFields(info, outFields); err != nil {
		return fmt.Errorf("client: InvokeRpc %s.%s: %w", symbolPath, methodName, err)
	}
	args, err := encodeRpcIn(info, inFields)
	if err != nil {
		return fmt.Errorf("client: InvokeRpc %s.%s: %w", symbolPath, methodName, err)
	}
	data, err := c.ReadWrite(ads.IGrpRpcCall, 0, rpcCallReadSize,
		buildRpcCall(symbolPath, methodName, args))
	if err != nil {
		if errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateRpcInfo(key)
		}
		return err
	}
	ret, outs, err := parseRpcSegments(data, info)
	if err != nil {
		return fmt.Errorf("client: InvokeRpc %s.%s: %w", symbolPath, methodName, err)
	}
	if err := fillRpcOut(info, outFields, ret, outs); err != nil {
		return fmt.Errorf("client: InvokeRpc %s.%s: %w", symbolPath, methodName, err)
	}
	return nil
}

// rpcStructFields returns the fields of a struct
// pointer; a nil result means "no struct given".
func rpcStructFields(v any) ([]reflect.Value, error) {
	if v == nil {
		return nil, nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer {
		return nil, fmt.Errorf("got %T, want a struct pointer", v)
	}
	if rv.IsNil() {
		return nil, nil // a typed nil counts as absent
	}
	sv := rv.Elem()
	if sv.Kind() != reflect.Struct {
		return nil, fmt.Errorf("got pointer to %s, want a struct pointer", sv.Kind())
	}
	fields := make([]reflect.Value, sv.NumField())
	for i := range fields {
		f := sv.Field(i)
		if !f.CanSet() {
			return nil, fmt.Errorf("field %d (%s) is unexported",
				i, sv.Type().Field(i).Name)
		}
		fields[i] = f
	}
	return fields, nil
}

// checkRpcArgs validates struct shapes against the
// cached method declaration.
func checkRpcArgs(info *rpcMethodInfo, inFields, outFields []reflect.Value) error {
	if len(inFields) != len(info.in) {
		return fmt.Errorf("%d input parameters declared, %d input fields given",
			len(info.in), len(inFields))
	}
	want := len(info.out)
	if info.ret.dataType != symbol.VOID {
		want++
	}
	if len(outFields) != want {
		return fmt.Errorf("%d output values expected (return value first), %d output fields given",
			want, len(outFields))
	}
	return nil
}

// checkRpcOutFields validates OUT field types
// before any wire traffic.
func checkRpcOutFields(info *rpcMethodInfo, fields []reflect.Value) error {
	i := 0
	if info.ret.dataType != symbol.VOID {
		if err := rpcOutFieldOK(info.ret, fields[0]); err != nil {
			return fmt.Errorf("return value: %w", err)
		}
		i = 1
	}
	for j := range info.out {
		if err := rpcOutFieldOK(info.out[j], fields[i+j]); err != nil {
			return fmt.Errorf("output %d: %w", j, err)
		}
	}
	return nil
}

// rpcOutFieldOK reports whether fv can hold a value
// of the declared parameter type.
func rpcOutFieldOK(p rpcParamInfo, fv reflect.Value) error {
	switch p.dataType {
	case symbol.VOID:
		return errors.New("VOID parameter has no value")
	case symbol.STRING, symbol.WSTRING:
		if fv.Kind() == reflect.String {
			return nil
		}
		if fv.Kind() == reflect.Array && rpcCharArrayType(p.dataType, p.size, fv.Type()) {
			return nil
		}
		return fmt.Errorf("got %s, want string or %s",
			fv.Type(), rpcCharArrayTypeName(p.dataType, p.size))
	case symbol.BIGTYPE:
		if (fv.Kind() == reflect.Slice || fv.Kind() == reflect.Array) &&
			fv.Type().Elem().Kind() == reflect.Uint8 {
			return nil
		}
		return fmt.Errorf("got %s, want []byte or [N]byte", fv.Type())
	default:
		if bt, ok := rpcScalarTypes[p.dataType]; ok && fv.Kind() == bt.Kind() {
			return nil
		}
		return fmt.Errorf("got %s, want %s", fv.Type(), rpcTypeName(p.dataType))
	}
}

// encodeRpcIn encodes IN fields against the
// declaration, positionally.
func encodeRpcIn(info *rpcMethodInfo, fields []reflect.Value) ([][]byte, error) {
	args := make([][]byte, len(fields))
	for i, f := range fields {
		p := info.in[i]
		b, err := rpcEncodeField(p.dataType, p.size, f)
		if err != nil {
			return nil, fmt.Errorf("input %d: %w", i, err)
		}
		args[i] = b
	}
	return args, nil
}

// rpcEncodeField encodes one IN field by declared
// type; the field's Go type must match.
func rpcEncodeField(dt uint32, size int, fv reflect.Value) ([]byte, error) {
	switch dt {
	case symbol.VOID:
		return nil, errors.New("VOID parameter cannot be passed")
	case symbol.STRING, symbol.WSTRING:
		return rpcEncodeStringField(dt, size, fv)
	case symbol.BIGTYPE:
		return rpcEncodeBytesField(fv)
	default:
		return rpcEncodeScalarField(dt, size, fv)
	}
}

// rpcEncodeStringField encodes a STRING/WSTRING IN
// field: a Go string or an exact-size char array.
func rpcEncodeStringField(dt uint32, size int, fv reflect.Value) ([]byte, error) {
	switch fv.Kind() {
	case reflect.String:
		return symbol.RpcEncodeParam(dt, size, fv.String())
	case reflect.Array:
		if rpcCharArrayType(dt, size, fv.Type()) {
			return arrayBytes(fv), nil
		}
	}
	return nil, fmt.Errorf("got %s, want string or %s",
		fv.Type(), rpcCharArrayTypeName(dt, size))
}

// rpcEncodeBytesField encodes a BIGTYPE IN field:
// a []byte slice.
func rpcEncodeBytesField(fv reflect.Value) ([]byte, error) {
	if fv.Kind() != reflect.Slice || fv.Type().Elem().Kind() != reflect.Uint8 {
		return nil, fmt.Errorf("got %s, want []byte", fv.Type())
	}
	b := fv.Bytes()
	out := make([]byte, len(b))
	copy(out, b)
	return out, nil
}

// rpcEncodeScalarField encodes one scalar IN field,
// converting named types to their base type.
func rpcEncodeScalarField(dt uint32, size int, fv reflect.Value) ([]byte, error) {
	bt, ok := rpcScalarTypes[dt]
	if !ok || fv.Kind() != bt.Kind() {
		return nil, fmt.Errorf("got %s, want %s", fv.Type(), rpcTypeName(dt))
	}
	return symbol.RpcEncodeParam(dt, size, fv.Convert(bt).Interface())
}

// fillRpcOut decodes response segments into the OUT
// struct fields, positionally.
func fillRpcOut(info *rpcMethodInfo, fields []reflect.Value, ret []byte, outs [][]byte) error {
	i := 0
	if info.ret.dataType != symbol.VOID {
		if err := rpcDecodeField(info.ret, ret, fields[0]); err != nil {
			return fmt.Errorf("return value: %w", err)
		}
		i = 1
	}
	for j, ob := range outs {
		if err := rpcDecodeField(info.out[j], ob, fields[i+j]); err != nil {
			return fmt.Errorf("output %d: %w", j, err)
		}
	}
	return nil
}

// rpcDecodeField writes one decoded parameter into
// its OUT struct field.
func rpcDecodeField(p rpcParamInfo, b []byte, fv reflect.Value) error {
	switch p.dataType {
	case symbol.VOID:
		return errors.New("VOID parameter has no value")
	case symbol.STRING, symbol.WSTRING:
		return rpcDecodeStringField(p, b, fv)
	case symbol.BIGTYPE:
		return rpcDecodeBytesField(b, fv)
	default:
		return rpcDecodeScalarField(p, b, fv)
	}
}

// rpcDecodeStringField fills a STRING/WSTRING OUT
// field: a Go string or an exact-size char array.
func rpcDecodeStringField(p rpcParamInfo, b []byte, fv reflect.Value) error {
	switch fv.Kind() {
	case reflect.String:
		var s string
		var err error
		if p.dataType == symbol.STRING {
			s, err = symbol.DecodePlcString(b)
		} else {
			s, err = symbol.DecodePlcWString(b)
		}
		if err != nil {
			return err
		}
		fv.SetString(s)
		return nil
	case reflect.Array:
		if !rpcCharArrayType(p.dataType, p.size, fv.Type()) {
			break
		}
		if len(b) != p.size {
			return fmt.Errorf("got %d bytes, want %d", len(b), p.size)
		}
		bytesToArray(b, fv)
		return nil
	}
	return fmt.Errorf("got %s, want string or %s",
		fv.Type(), rpcCharArrayTypeName(p.dataType, p.size))
}

// rpcDecodeBytesField fills a BIGTYPE OUT field: a
// []byte slice or an exact-size [N]byte array.
func rpcDecodeBytesField(b []byte, fv reflect.Value) error {
	switch {
	case fv.Kind() == reflect.Slice && fv.Type().Elem().Kind() == reflect.Uint8:
		out := make([]byte, len(b))
		copy(out, b)
		fv.SetBytes(out)
		return nil
	case fv.Kind() == reflect.Array && fv.Type().Elem().Kind() == reflect.Uint8 &&
		fv.Len() == len(b):
		bytesToArray(b, fv)
		return nil
	}
	return fmt.Errorf("got %s, want []byte or [N]byte", fv.Type())
}

// rpcDecodeScalarField decodes one scalar OUT value
// into its field, converting named types.
func rpcDecodeScalarField(p rpcParamInfo, b []byte, fv reflect.Value) error {
	bt, ok := rpcScalarTypes[p.dataType]
	if !ok || fv.Kind() != bt.Kind() {
		return fmt.Errorf("got %s, want %s", fv.Type(), rpcTypeName(p.dataType))
	}
	v, err := symbol.RpcDecodeParam(p.dataType, b)
	if err != nil {
		return err
	}
	fv.Set(reflect.ValueOf(v).Convert(fv.Type()))
	return nil
}

// rpcCharArrayType reports whether t is the char
// array the STRING/WSTRING declaration maps to.
func rpcCharArrayType(dt uint32, size int, t reflect.Type) bool {
	if t.Kind() != reflect.Array {
		return false
	}
	if dt == symbol.STRING {
		return t.Elem().Kind() == reflect.Uint8 && t.Len() == size
	}
	return t.Elem().Kind() == reflect.Uint16 && 2*t.Len() == size
}

// rpcCharArrayTypeName names the char array type a
// STRING/WSTRING declaration maps to.
func rpcCharArrayTypeName(dt uint32, size int) string {
	if dt == symbol.WSTRING {
		return fmt.Sprintf("[%d]uint16", size/2)
	}
	return fmt.Sprintf("[%d]byte", size)
}

// rpcTypeName names a DT code for error messages.
func rpcTypeName(dt uint32) string {
	if bt, ok := rpcScalarTypes[dt]; ok {
		return bt.String()
	}
	switch dt {
	case symbol.VOID:
		return "VOID"
	case symbol.STRING:
		return "STRING"
	case symbol.WSTRING:
		return "WSTRING"
	case symbol.BIGTYPE:
		return "BIGTYPE"
	}
	return fmt.Sprintf("DT 0x%X", dt)
}

// arrayBytes copies a fixed char array's memory as
// little-endian bytes.
func arrayBytes(fv reflect.Value) []byte {
	n := fv.Len()
	es := int(fv.Type().Elem().Size())
	out := make([]byte, n*es)
	for i := 0; i < n; i++ {
		e := fv.Index(i).Uint()
		for j := 0; j < es; j++ {
			out[i*es+j] = byte(e >> (8 * j))
		}
	}
	return out
}

// bytesToArray copies little-endian bytes into a
// fixed char array field; lengths must match.
func bytesToArray(b []byte, fv reflect.Value) {
	es := int(fv.Type().Elem().Size())
	for i := 0; i < fv.Len(); i++ {
		var e uint64
		for j := 0; j < es; j++ {
			e |= uint64(b[i*es+j]) << (8 * j)
		}
		fv.Index(i).SetUint(e)
	}
}
