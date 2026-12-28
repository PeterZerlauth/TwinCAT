package ads

import "fmt"

// Struct support: a STRUCT is one BIGTYPE symbol
// holding its fields' memory image. TC3's default pack
// mode aligns members (8-byte system alignment); the
// pack_mode '0'/'1' attribute packs them.

// StructLayout selects how struct fields sit in memory.
type StructLayout int

const (
	// LayoutAligned: per-field alignment capped at 8 —
	// the TC3 default pack mode (no pack_mode attribute).
	LayoutAligned StructLayout = iota
	// LayoutPacked: fields back-to-back, no padding —
	// DUTs with {attribute 'pack_mode' := '0' or '1'}.
	LayoutPacked
)

// String names the layout for diagnostics.
func (l StructLayout) String() string {
	if l == LayoutAligned {
		return "aligned"
	}
	return "packed"
}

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

// fieldAlign returns a field's natural alignment: its
// size capped at 8; string buffers align to 1 byte.
func fieldAlign(f StructField) (int, bool) {
	switch f.DataType {
	case DTString, DTWString:
		return 1, true
	}
	n, ok := StructFieldSize(f)
	if !ok {
		return 0, false
	}
	if n > 8 {
		return 8, true
	}
	return n, true
}

// structOffsets returns each field's image offset and
// the total image size under the given layout.
func structOffsets(layout StructLayout, fields []StructField) ([]int, int, error) {
	offsets := make([]int, len(fields))
	offset := 0
	maxAlign := 1
	for i, f := range fields {
		size, ok := StructFieldSize(f)
		if !ok {
			return nil, 0, fmt.Errorf("field %d (%s) has no fixed wire size", i, f.Name)
		}
		if layout == LayoutAligned {
			align, _ := fieldAlign(f)
			if offset%align != 0 {
				offset += align - offset%align
			}
			if align > maxAlign {
				maxAlign = align
			}
		}
		offsets[i] = offset
		offset += size
	}
	if layout == LayoutAligned && offset%maxAlign != 0 {
		offset += maxAlign - offset%maxAlign
	}
	return offsets, offset, nil
}

// StructImageSize returns the image size the fields
// occupy under the given layout.
func StructImageSize(layout StructLayout, fields []StructField) (int, error) {
	_, size, err := structOffsets(layout, fields)
	if err != nil {
		return 0, fmt.Errorf("ads: struct size: %w", err)
	}
	return size, nil
}

// EncodeStructValue encodes values to a wire image
// under the given layout. Inverse: DecodeStructValue.
func EncodeStructValue(layout StructLayout, fields []StructField, values []any) ([]byte, error) {
	if len(fields) != len(values) {
		return nil, fmt.Errorf("ads: struct encode: %d fields but %d values", len(fields), len(values))
	}
	offsets, size, err := structOffsets(layout, fields)
	if err != nil {
		return nil, fmt.Errorf("ads: struct encode: %w", err)
	}
	out := make([]byte, size)
	for i, f := range fields {
		b, err := RpcEncodeParam(f.DataType, f.Size, values[i])
		if err != nil {
			return nil, fmt.Errorf("ads: struct encode: field %d (%s): %w", i, f.Name, err)
		}
		// structOffsets already validated the field size.
		n, _ := StructFieldSize(f)
		if len(b) != n {
			return nil, fmt.Errorf("ads: struct encode: field %d (%s) encoded to %d bytes, want %d",
				i, f.Name, len(b), n)
		}
		copy(out[offsets[i]:], b)
	}
	return out, nil
}

// DecodeStructValue decodes a STRUCT image under the
// given layout; padding gaps and trailing pad are skipped.
func DecodeStructValue(layout StructLayout, fields []StructField, data []byte) ([]any, error) {
	offsets, size, err := structOffsets(layout, fields)
	if err != nil {
		return nil, fmt.Errorf("ads: struct decode: %w", err)
	}
	if len(data) < size {
		return nil, fmt.Errorf("ads: struct decode: image is %d bytes, layout needs %d", len(data), size)
	}
	out := make([]any, 0, len(fields))
	for i, f := range fields {
		n, _ := StructFieldSize(f)
		v, err := RpcDecodeParam(f.DataType, data[offsets[i]:offsets[i]+n])
		if err != nil {
			return nil, fmt.Errorf("ads: struct decode: field %d (%s): %w", i, f.Name, err)
		}
		out = append(out, v)
	}
	return out, nil
}
