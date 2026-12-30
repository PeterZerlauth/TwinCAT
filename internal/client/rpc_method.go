package client

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// TC3 RPC method calls: the method handle comes from
// "<symbolPath>#<methodName>" and the call is one
// CmdReadWrite on 0xF005 with that handle.

// InvokeRpcMethod calls a PLC method on a TC3 device.
//
// in and out are pointers to structs whose fields map
// positionally onto the IN parameters, and the return
// value plus OUT parameters. Go field types fix the
// wire format: int32 is DINT (4-byte LE), float32 is
// REAL, [N]byte is STRING(N-1) (caller NUL-terminates),
// [N]uint16 is WSTRING(N-1). Pass nil for a side the
// method does not have.
func (c *Client) InvokeRpcMethod(symbolPath, methodName string, in, out any) error {
	name := symbolPath + "#" + methodName

	// Fail on bad struct shapes before any wire traffic.
	if out != nil {
		rv := reflect.ValueOf(out)
		if rv.Kind() != reflect.Pointer || rv.IsNil() {
			return errors.New("client.InvokeRpcMethod: out must be a non-nil struct pointer")
		}
	}
	writeData, err := rpcMethodEncode(in)
	if err != nil {
		return err
	}
	readSize, err := rpcMethodOutSize(out)
	if err != nil {
		return err
	}

	handle, err := c.CreateHandle(name)
	if err != nil {
		return fmt.Errorf("client.InvokeRpcMethod: %s: %w", name, err)
	}
	defer func() { _ = c.DeleteHandle(handle) }()

	data, err := c.ReadWrite(ads.IGrpSymValByHnd, handle, uint32(readSize), writeData)
	if err != nil {
		return fmt.Errorf("client.InvokeRpcMethod: %s: %w", name, err)
	}
	return rpcMethodFill(out, data)
}

// rpcMethodFields returns the fields of the struct
// behind v; a nil (or nil-pointer) v yields none.
func rpcMethodFields(v any) ([]reflect.Value, error) {
	if v == nil {
		return nil, nil
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, fmt.Errorf("client.InvokeRpcMethod: want struct, got %s", rv.Type())
	}
	fields := make([]reflect.Value, rv.NumField())
	for i := range fields {
		f := rv.Field(i)
		if !f.CanInterface() {
			return nil, fmt.Errorf("client.InvokeRpcMethod: field %s is unexported",
				rv.Type().Field(i).Name)
		}
		fields[i] = f
	}
	return fields, nil
}

// rpcMethodEncode packs the IN parameters of in.
func rpcMethodEncode(in any) ([]byte, error) {
	fields, err := rpcMethodFields(in)
	if err != nil {
		return nil, err
	}
	var data []byte
	for _, f := range fields {
		img, err := rpcArgImage(f)
		if err != nil {
			return nil, err
		}
		data = append(data, img...)
	}
	return data, nil
}

// rpcMethodOutSize sums the wire sizes of the out fields.
func rpcMethodOutSize(out any) (int, error) {
	fields, err := rpcMethodFields(out)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, f := range fields {
		n, err := rpcFieldSize(f)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// rpcMethodFill decodes the read image into out.
func rpcMethodFill(out any, data []byte) error {
	fields, err := rpcMethodFields(out)
	if err != nil {
		return err
	}
	off := 0
	for _, f := range fields {
		n, err := rpcFieldSize(f)
		if err != nil {
			return err
		}
		if off+n > len(data) {
			return fmt.Errorf("client.InvokeRpcMethod: read image too short: need %d bytes, got %d",
				off+n, len(data))
		}
		if err := rpcArgSet(f, data[off:off+n]); err != nil {
			return err
		}
		off += n
	}
	if off != len(data) {
		return fmt.Errorf("client.InvokeRpcMethod: %d unread bytes in read image", len(data)-off)
	}
	return nil
}

// rpcFieldSize returns the wire size of field f.
func rpcFieldSize(f reflect.Value) (int, error) {
	switch f.Kind() {
	case reflect.Bool, reflect.Int8, reflect.Uint8:
		return 1, nil
	case reflect.Int16, reflect.Uint16:
		return 2, nil
	case reflect.Int32, reflect.Uint32, reflect.Float32:
		return 4, nil
	case reflect.Int64, reflect.Uint64, reflect.Float64:
		return 8, nil
	case reflect.Array:
		return rpcArraySize(f)
	}
	return 0, fmt.Errorf("client.InvokeRpcMethod: unsupported field type %s", f.Type())
}

// rpcArraySize returns the wire size of a char-array
// field: [N]byte is STRING(N-1), [N]uint16 is WSTRING(N-1).
func rpcArraySize(f reflect.Value) (int, error) {
	switch f.Type().Elem().Kind() {
	case reflect.Uint8:
		return f.Len(), nil
	case reflect.Uint16:
		return 2 * f.Len(), nil
	}
	return 0, fmt.Errorf("client.InvokeRpcMethod: unsupported array type %s", f.Type())
}

// rpcArgImage returns the little-endian wire image of
// one scalar or char-array field.
func rpcArgImage(f reflect.Value) ([]byte, error) {
	switch f.Kind() {
	case reflect.Bool:
		if f.Bool() {
			return []byte{1}, nil
		}
		return []byte{0}, nil
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		b := make([]byte, 8)
		binary.LittleEndian.PutUint64(b, uint64(f.Int()))
		return b[:f.Type().Size()], nil
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		b := make([]byte, 8)
		binary.LittleEndian.PutUint64(b, f.Uint())
		return b[:f.Type().Size()], nil
	case reflect.Float32, reflect.Float64:
		return rpcFloatImage(f), nil
	case reflect.Array:
		return rpcArrayImage(f)
	}
	return nil, fmt.Errorf("client.InvokeRpcMethod: unsupported field type %s", f.Type())
}

func rpcFloatImage(f reflect.Value) []byte {
	if f.Kind() == reflect.Float32 {
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, math.Float32bits(float32(f.Float())))
		return b
	}
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, math.Float64bits(f.Float()))
	return b
}

func rpcArrayImage(f reflect.Value) ([]byte, error) {
	n, err := rpcArraySize(f)
	if err != nil {
		return nil, err
	}
	b := make([]byte, n)
	if f.Type().Elem().Kind() == reflect.Uint8 {
		reflect.Copy(reflect.ValueOf(b), f)
		return b, nil
	}
	for i := 0; i < f.Len(); i++ {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(f.Index(i).Uint()))
	}
	return b, nil
}

// rpcArgSet stores the wire image b into field f.
func rpcArgSet(f reflect.Value, b []byte) error {
	switch f.Kind() {
	case reflect.Bool:
		f.SetBool(b[0] != 0)
		return nil
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		f.SetInt(rpcIntFromImage(b))
		return nil
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		f.SetUint(rpcUintFromImage(b))
		return nil
	case reflect.Float32:
		f.SetFloat(float64(math.Float32frombits(uint32(rpcUintFromImage(b)))))
		return nil
	case reflect.Float64:
		f.SetFloat(math.Float64frombits(rpcUintFromImage(b)))
		return nil
	case reflect.Array:
		return rpcArraySet(f, b)
	}
	return fmt.Errorf("client.InvokeRpcMethod: unsupported field type %s", f.Type())
}

func rpcArraySet(f reflect.Value, b []byte) error {
	if f.Type().Elem().Kind() == reflect.Uint8 {
		reflect.Copy(f, reflect.ValueOf(b))
		return nil
	}
	for i := 0; i < f.Len(); i++ {
		f.Index(i).SetUint(uint64(binary.LittleEndian.Uint16(b[2*i:])))
	}
	return nil
}

// rpcIntFromImage sign-extends a little-endian image.
func rpcIntFromImage(b []byte) int64 {
	u := rpcUintFromImage(b)
	shift := 64 - uint(8*len(b))
	return int64(u<<shift) >> shift
}

func rpcUintFromImage(b []byte) uint64 {
	var u uint64
	for i := range b {
		u |= uint64(b[i]) << (8 * i)
	}
	return u
}
