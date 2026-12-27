package client

import (
	"fmt"
	"reflect"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// valueTypeFor maps the 11 scalar Go types to
// their ADS data type code and wire size.
func valueTypeFor[T any]() (uint32, uint32, bool) {
	var t T
	switch any(t).(type) {
	case bool:
		return ads.DTBool, 1, true
	case int8:
		return ads.DTSInt, 1, true
	case int16:
		return ads.DTInt, 2, true
	case int32:
		return ads.DTDInt, 4, true
	case int64:
		return ads.DTLInt, 8, true
	case uint8:
		return ads.DTByte, 1, true
	case uint16:
		return ads.DTWord, 2, true
	case uint32:
		return ads.DTDWord, 4, true
	case uint64:
		return ads.DTLWord, 8, true
	case float32:
		return ads.DTReal, 4, true
	case float64:
		return ads.DTLReal, 8, true
	default:
		return 0, 0, false
	}
}

// valueEntry resolves name and verifies the
// symbol's type and size match T exactly.
func valueEntry[T any](c *Client, name string) (ads.SymbolEntry, uint32, error) {
	dt, size, ok := valueTypeFor[T]()
	if !ok {
		var zero T
		return ads.SymbolEntry{}, 0, fmt.Errorf("client: unsupported value type %T", zero)
	}
	entry, err := c.symInfoFor(name)
	if err != nil {
		return ads.SymbolEntry{}, 0, err
	}
	if entry.DataType != dt || entry.Size != size {
		return ads.SymbolEntry{}, 0, fmt.Errorf(
			"client: %s is %s (%d bytes), want %s (%d bytes)",
			name, ads.DataTypeName(entry.DataType), entry.Size,
			ads.DataTypeName(dt), size)
	}
	return entry, dt, nil
}

// structFieldDT maps a Go scalar field type to its
// ADS data type code and wire size.
func structFieldDT(t reflect.Type) (uint32, int, bool) {
	switch t.Kind() {
	case reflect.Bool:
		return ads.DTBool, 1, true
	case reflect.Int8:
		return ads.DTSInt, 1, true
	case reflect.Int16:
		return ads.DTInt, 2, true
	case reflect.Int32:
		return ads.DTDInt, 4, true
	case reflect.Int64:
		return ads.DTLInt, 8, true
	case reflect.Uint8:
		return ads.DTByte, 1, true
	case reflect.Uint16:
		return ads.DTWord, 2, true
	case reflect.Uint32:
		return ads.DTDWord, 4, true
	case reflect.Uint64:
		return ads.DTLWord, 8, true
	case reflect.Float32:
		return ads.DTReal, 4, true
	case reflect.Float64:
		return ads.DTLReal, 8, true
	default:
		return 0, 0, false
	}
}

// structFieldList maps rv's exported scalar fields, in
// declaration order, to PLC struct field declarations.
// withValues fills Value from rv for encoding.
func structFieldList(rv reflect.Value, withValues bool) ([]ads.StructField, error) {
	t := rv.Type()
	fields := make([]ads.StructField, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if sf.PkgPath != "" {
			return nil, fmt.Errorf("client: struct field %s.%s is unexported", t.Name(), sf.Name)
		}
		dt, _, ok := structFieldDT(sf.Type)
		if !ok {
			return nil, fmt.Errorf("client: struct field %s.%s (%s) is not a supported scalar",
				t.Name(), sf.Name, sf.Type)
		}
		f := ads.StructField{Name: sf.Name, DataType: dt}
		if withValues {
			f.Value = rv.Field(i).Interface()
		}
		fields = append(fields, f)
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("client: %s has no exported scalar fields", t.Name())
	}
	return fields, nil
}

// ReadValue reads name and decodes the value as T. T
// may be a scalar, a string, or a struct (see below).
func ReadValue[T any](c *Client, name string) (T, error) {
	var zero T
	rv := reflect.ValueOf(&zero).Elem()
	switch rv.Kind() {
	case reflect.String:
		return readPlcStringValue[T](c, name, rv)
	case reflect.Struct:
		return readStructValue[T](c, name, rv)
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
	data, err := c.ReadByHandle(entry.IOffset, entry.Size)
	if err != nil {
		return zero, err
	}
	decoded, err := ads.DecodeValue(dt, data)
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
	if entry.DataType != ads.DTString && entry.DataType != ads.DTWString {
		return zero, fmt.Errorf("client: %s is %s, want STRING or WSTRING",
			name, ads.DataTypeName(entry.DataType))
	}
	data, err := c.ReadByHandle(entry.IOffset, entry.Size)
	if err != nil {
		return zero, err
	}
	decoded, err := ads.DecodeValue(entry.DataType, data)
	if err != nil {
		return zero, err
	}
	s, ok := decoded.(string)
	if !ok {
		return zero, fmt.Errorf("client: %s: value is not a string", name)
	}
	return reflect.ValueOf(s).Convert(rv.Type()).Interface().(T), nil
}

// readStructValue reads a BIGTYPE struct symbol into T.
// Go fields map positionally to PLC members (packed).
func readStructValue[T any](c *Client, name string, rv reflect.Value) (T, error) {
	var zero T
	fields, err := structFieldList(rv, false)
	if err != nil {
		return zero, err
	}
	entry, err := c.symInfoFor(name)
	if err != nil {
		return zero, err
	}
	if entry.DataType != ads.DTBigType {
		return zero, fmt.Errorf("client: %s is %s, not a BIGTYPE struct",
			name, ads.DataTypeName(entry.DataType))
	}
	total := 0
	for _, f := range fields {
		n, _ := ads.StructFieldSize(f)
		total += n
	}
	if total != int(entry.Size) {
		return zero, fmt.Errorf("client: %s is a %d-byte struct, Go fields sum to %d bytes",
			name, entry.Size, total)
	}
	data, err := c.ReadByHandle(entry.IOffset, entry.Size)
	if err != nil {
		return zero, err
	}
	vals, err := ads.DecodeStructValue(fields, data)
	if err != nil {
		return zero, err
	}
	for i, v := range vals {
		rv.Field(i).Set(reflect.ValueOf(v))
	}
	return rv.Interface().(T), nil
}

// WriteValue encodes v and writes it to name. T may
// be a scalar, a string, or a struct (see above).
func WriteValue[T any](c *Client, name string, v T) error {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return writePlcString(c, name, rv.String())
	case reflect.Struct:
		return writeStructValue(c, name, rv)
	}
	return writeScalarValue(c, name, v)
}

// writeScalarValue encodes v as a scalar and writes it.
func writeScalarValue[T any](c *Client, name string, v T) error {
	entry, dt, err := valueEntry[T](c, name)
	if err != nil {
		return err
	}
	data, err := ads.EncodeValue(dt, v)
	if err != nil {
		return err
	}
	return c.WriteByHandle(entry.IOffset, data)
}

// writePlcString encodes s as STRING/WSTRING, writes it.
func writePlcString(c *Client, name string, s string) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	var data []byte
	switch entry.DataType {
	case ads.DTString:
		data, err = ads.EncodePlcString(s, int(entry.Size))
	case ads.DTWString:
		data, err = ads.EncodePlcWString(s, int(entry.Size))
	default:
		return fmt.Errorf("client: %s is %s, want STRING or WSTRING",
			name, ads.DataTypeName(entry.DataType))
	}
	if err != nil {
		return err
	}
	return c.WriteByHandle(entry.IOffset, data)
}

// writeStructValue encodes rv's fields and writes them.
func writeStructValue(c *Client, name string, rv reflect.Value) error {
	fields, err := structFieldList(rv, true)
	if err != nil {
		return err
	}
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	if entry.DataType != ads.DTBigType {
		return fmt.Errorf("client: %s is %s, not a BIGTYPE struct",
			name, ads.DataTypeName(entry.DataType))
	}
	data, err := ads.EncodeStructValue(fields, ads.FieldValues(fields))
	if err != nil {
		return err
	}
	if len(data) != int(entry.Size) {
		return fmt.Errorf("client: %s is a %d-byte struct, fields sum to %d bytes",
			name, entry.Size, len(data))
	}
	return c.WriteByHandle(entry.IOffset, data)
}
