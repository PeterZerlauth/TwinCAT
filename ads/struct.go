package ads

import "fmt"

// Struct support: a STRUCT is a packed field image.
// No alignment padding; layout is server-defined.

// StructField declares one field of a PLC STRUCT.
// Name is diagnostic; Size is the STRING buffer size.
type StructField struct {
	Name     string
	DataType uint32
	Size     int
	Value    any
}

// Field declares a fixed-size struct field with value.
// Use StringField/WStringField for STRING/WSTRING.
func Field(name string, dataType uint32, value any) StructField {
	return StructField{Name: name, DataType: dataType, Value: value}
}

// StringField declares a STRING struct field.
// Size is the NUL-terminated buffer size (≥ 1).
func StringField(name string, size int, value string) StructField {
	return StructField{Name: name, DataType: DTString, Size: size, Value: value}
}

// WStringField declares a WSTRING struct field.
// Size is the UTF-16 buffer size (even, ≥ 2).
func WStringField(name string, size int, value string) StructField {
	return StructField{Name: name, DataType: DTWString, Size: size, Value: value}
}

// FieldValues extracts each field's Value in order.
func FieldValues(fields []StructField) []any {
	values := make([]any, len(fields))
	for i, f := range fields {
		values[i] = f.Value
	}
	return values
}

// StructFieldSize returns a field's wire size.
// false for BIGTYPE, VOID or unknown types.
func StructFieldSize(f StructField) (int, bool) {
	switch f.DataType {
	case DTString:
		if f.Size < 1 {
			return 0, false
		}
		return f.Size, true
	case DTWString:
		if f.Size < 2 || f.Size%2 != 0 {
			return 0, false
		}
		return f.Size, true
	default:
		// Fixed-size types share the array element-size table.
		return ArrayElemSize(f.DataType)
	}
}

// EncodeStructValue encodes values to a wire image.
// Packed layout; inverse is DecodeStructValue.
func EncodeStructValue(fields []StructField, values []any) ([]byte, error) {
	if len(fields) != len(values) {
		return nil, fmt.Errorf("ads: struct encode: %d fields but %d values", len(fields), len(values))
	}
	out := make([]byte, 0)
	for i, f := range fields {
		size, ok := StructFieldSize(f)
		if !ok {
			return nil, fmt.Errorf("ads: struct encode: field %d (%s) has no fixed wire size", i, f.Name)
		}
		b, err := RpcEncodeParam(f.DataType, f.Size, values[i])
		if err != nil {
			return nil, fmt.Errorf("ads: struct encode: field %d (%s): %w", i, f.Name, err)
		}
		if len(b) != size {
			return nil, fmt.Errorf("ads: struct encode: field %d (%s) encoded to %d bytes, want %d",
				i, f.Name, len(b), size)
		}
		out = append(out, b...)
	}
	return out, nil
}

// DecodeStructValue decodes a packed STRUCT image.
// Inverse of EncodeStructValue.
func DecodeStructValue(fields []StructField, data []byte) ([]any, error) {
	offset := 0
	out := make([]any, 0, len(fields))
	for i, f := range fields {
		size, ok := StructFieldSize(f)
		if !ok {
			return nil, fmt.Errorf("ads: struct decode: field %d (%s) has no fixed wire size", i, f.Name)
		}
		if offset+size > len(data) {
			return nil, fmt.Errorf("ads: struct decode: field %d (%s) needs %d bytes at offset %d, image holds %d",
				i, f.Name, size, offset, len(data))
		}
		v, err := RpcDecodeParam(f.DataType, data[offset:offset+size])
		if err != nil {
			return nil, fmt.Errorf("ads: struct decode: field %d (%s): %w", i, f.Name, err)
		}
		out = append(out, v)
		offset += size
	}
	if offset != len(data) {
		return nil, fmt.Errorf("ads: struct decode: image is %d bytes, layout sums to %d", len(data), offset)
	}
	return out, nil
}
