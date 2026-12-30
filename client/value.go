package client

import (
	"fmt"
	"reflect"

	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// valueTypeFor maps the 11 scalar Go types to
// their ADS data type code and wire size.
func valueTypeFor[T any]() (uint32, uint32, bool) {
	var t T
	switch any(t).(type) {
	case bool:
		return symbol.BOOL, 1, true
	case int8:
		return symbol.SINT, 1, true
	case int16:
		return symbol.INT, 2, true
	case int32:
		return symbol.DINT, 4, true
	case int64:
		return symbol.LINT, 8, true
	case uint8:
		return symbol.BYTE, 1, true
	case uint16:
		return symbol.WORD, 2, true
	case uint32:
		return symbol.DWORD, 4, true
	case uint64:
		return symbol.LWORD, 8, true
	case float32:
		return symbol.REAL, 4, true
	case float64:
		return symbol.LREAL, 8, true
	default:
		return 0, 0, false
	}
}

// valueEntry resolves name and verifies the
// symbol's type and size match T exactly.
func valueEntry[T any](c *Client, name string) (symbol.SymbolEntry, uint32, error) {
	dt, size, ok := valueTypeFor[T]()
	if !ok {
		var zero T
		return symbol.SymbolEntry{}, 0, fmt.Errorf("client: unsupported value type %T", zero)
	}
	entry, err := c.symInfoFor(name)
	if err != nil {
		return symbol.SymbolEntry{}, 0, err
	}
	if entry.DataType != dt || entry.Size != size {
		return symbol.SymbolEntry{}, 0, fmt.Errorf(
			"client: %s is %s (%d bytes), want %s (%d bytes)",
			name, symbol.DataTypeName(entry.DataType), entry.Size,
			symbol.DataTypeName(dt), size)
	}
	return entry, dt, nil
}

// ReadValue reads name and decodes the value as T. T
// may be a scalar or a string.
//
// Package-level, not a method: Go forbids type
// parameters on methods (like binary.Read).
func ReadValue[T any](c *Client, name string) (T, error) {
	var zero T
	rv := reflect.ValueOf(&zero).Elem()
	switch rv.Kind() {
	case reflect.String:
		return readPlcStringValue[T](c, name, rv)
	}
	return readScalarValue[T](c, name)
}

// readScalarValue reads name and decodes a scalar T.
func readScalarValue[T any](c *Client, name string) (T, error) {
	var zero T
	entry, dt, err := valueEntry[T](c, name)
	if err != nil {
		return zero, err
	}
	// The upload's IOffset is not always a handle (TC3
	// reports addresses); resolve the real one via 0xF003.
	handle, err := c.CreateHandle(name)
	if err != nil {
		return zero, err
	}
	data, err := c.ReadByHandle(handle, entry.Size)
	if err != nil {
		return zero, err
	}
	decoded, err := symbol.DecodeValue(dt, data)
	if err != nil {
		return zero, err
	}
	out, ok := decoded.(T)
	if !ok {
		return zero, fmt.Errorf("client: %s: value does not match %T", name, zero)
	}
	return out, nil
}

// readPlcStringValue reads a STRING/WSTRING symbol as T.
func readPlcStringValue[T any](c *Client, name string, rv reflect.Value) (T, error) {
	var zero T
	entry, err := c.symInfoFor(name)
	if err != nil {
		return zero, err
	}
	if entry.DataType != symbol.STRING && entry.DataType != symbol.WSTRING {
		return zero, fmt.Errorf("client: %s is %s, want STRING or WSTRING",
			name, symbol.DataTypeName(entry.DataType))
	}
	// The upload's IOffset is not always a handle (TC3
	// reports addresses); resolve the real one via 0xF003.
	handle, err := c.CreateHandle(name)
	if err != nil {
		return zero, err
	}
	data, err := c.ReadByHandle(handle, entry.Size)
	if err != nil {
		return zero, err
	}
	decoded, err := symbol.DecodeValue(entry.DataType, data)
	if err != nil {
		return zero, err
	}
	s, ok := decoded.(string)
	if !ok {
		return zero, fmt.Errorf("client: %s: value is not a string", name)
	}
	out, ok := reflect.ValueOf(s).Convert(rv.Type()).Interface().(T)
	if !ok {
		return zero, fmt.Errorf("client: %s: cannot convert to %s", name, rv.Type())
	}
	return out, nil
}

// WriteValue encodes v and writes it to name. T may
// be a scalar or a string.
//
// Package-level, not a method: Go forbids type
// parameters on methods (like binary.Read).
func WriteValue[T any](c *Client, name string, v T) error {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return writePlcString(c, name, rv.String())
	}
	return writeScalarValue(c, name, v)
}

// writeScalarValue encodes v as a scalar and writes it.
func writeScalarValue[T any](c *Client, name string, v T) error {
	_, dt, err := valueEntry[T](c, name)
	if err != nil {
		return err
	}
	data, err := symbol.EncodeValue(dt, v)
	if err != nil {
		return err
	}
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}

// writePlcString encodes s as STRING/WSTRING, writes it.
func writePlcString(c *Client, name string, s string) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	var data []byte
	switch entry.DataType {
	case symbol.STRING:
		data, err = symbol.EncodePlcString(s, int(entry.Size))
	case symbol.WSTRING:
		data, err = symbol.EncodePlcWString(s, int(entry.Size))
	default:
		return fmt.Errorf("client: %s is %s, want STRING or WSTRING",
			name, symbol.DataTypeName(entry.DataType))
	}
	if err != nil {
		return err
	}
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}
