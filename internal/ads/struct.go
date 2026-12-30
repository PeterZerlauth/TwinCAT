package ads

import "fmt"

// Struct support: a STRUCT is one BIGTYPE symbol
// holding its fields' memory image. TC3's default pack
// mode aligns members (8-byte system alignment); the
// pack_mode '0'/'1' attribute packs them. Nested STRUCT
// fields are allowed: a BIGTYPE field carries either
// nested fields ([]StructField) or a raw sub-image
// ([]byte) in its Value.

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
// A BIGTYPE field takes nested []StructField fields or
// a raw []byte sub-image as its Value.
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
	return StructField{Name: name, DataType: STRING, Size: size, Value: value}
}

// WStringField declares a WSTRING struct field.
// Size is the UTF-16 buffer size (even, ≥ 2).
func WStringField(name string, size int, value string) StructField {
	return StructField{Name: name, DataType: WSTRING, Size: size, Value: value}
}

// NestedStructField declares a nested STRUCT field.
// The nested fields carry their own values.
func NestedStructField(name string, fields []StructField) StructField {
	return StructField{Name: name, DataType: BIGTYPE, Value: fields}
}

// RawStructField declares a nested STRUCT field as a
// raw sub-image; Size is the sub-image size.
func RawStructField(name string, size int, image []byte) StructField {
	return StructField{Name: name, DataType: BIGTYPE, Size: size, Value: image}
}

// FieldValues extracts each field's Value in order.
func FieldValues(fields []StructField) []any {
	values := make([]any, len(fields))
	for i, f := range fields {
		values[i] = f.Value
	}
	return values
}

// StructFieldSize returns a fixed-size field's wire
// size. false for BIGTYPE (size nested fields with
// StructImageSize), VOID or unknown types.
func StructFieldSize(f StructField) (int, bool) {
	switch f.DataType {
	case STRING:
		if f.Size < 1 {
			return 0, false
		}
		return f.Size, true
	case WSTRING:
		if f.Size < 2 || f.Size%2 != 0 {
			return 0, false
		}
		return f.Size, true
	default:
		// Fixed-size types share the array element-size table.
		return ArrayElemSize(f.DataType)
	}
}

// structFieldSize returns a field's wire size under the
// layout; BIGTYPE fields recurse or take the raw image.
func structFieldSize(layout StructLayout, f StructField) (int, error) {
	if f.DataType != BIGTYPE {
		n, ok := StructFieldSize(f)
		if !ok {
			return 0, fmt.Errorf("has no fixed wire size")
		}
		return n, nil
	}
	switch v := f.Value.(type) {
	case []StructField:
		n, err := StructImageSize(layout, v)
		if err != nil {
			return 0, err
		}
		return n, nil
	case []byte:
		if f.Size > 0 && f.Size != len(v) {
			return 0, fmt.Errorf("declares Size %d but the image is %d bytes", f.Size, len(v))
		}
		return len(v), nil
	default:
		return 0, fmt.Errorf("BIGTYPE needs a []StructField or []byte value, got %T", f.Value)
	}
}

// structFieldAlign returns a field's natural alignment
// per the Beckhoff Alignment page: a nested struct sits
// at a multiple of its largest member's alignment, capped
// at 8; string buffers align to 1 byte.
func structFieldAlign(layout StructLayout, f StructField) (int, error) {
	switch f.DataType {
	case STRING, WSTRING:
		return 1, nil
	}
	if f.DataType == BIGTYPE {
		if v, ok := f.Value.([]StructField); ok {
			return structMaxAlign(layout, v)
		}
	}
	n, err := structFieldSize(layout, f)
	if err != nil {
		return 0, err
	}
	if n > 8 {
		return 8, nil
	}
	return n, nil
}

// structMaxAlign returns the alignment a field list
// demands: the largest member alignment, capped at 8.
func structMaxAlign(layout StructLayout, fields []StructField) (int, error) {
	maxAlign := 1
	for _, f := range fields {
		a, err := structFieldAlign(layout, f)
		if err != nil {
			return 0, err
		}
		if a > maxAlign {
			maxAlign = a
		}
	}
	if maxAlign > 8 {
		maxAlign = 8
	}
	return maxAlign, nil
}

// structOffsets returns each field's image offset, the
// total image size and the largest member alignment.
func structOffsets(layout StructLayout, fields []StructField) ([]int, int, int, error) {
	offsets := make([]int, len(fields))
	offset := 0
	maxAlign := 1
	for i, f := range fields {
		size, err := structFieldSize(layout, f)
		if err != nil {
			return nil, 0, 0, fmt.Errorf("field %d (%s): %w", i, f.Name, err)
		}
		if layout == LayoutAligned {
			align, err := structFieldAlign(layout, f)
			if err != nil {
				return nil, 0, 0, fmt.Errorf("field %d (%s): %w", i, f.Name, err)
			}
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
	return offsets, offset, maxAlign, nil
}

// StructImageSize returns the image size the fields
// occupy under the given layout.
func StructImageSize(layout StructLayout, fields []StructField) (int, error) {
	_, size, _, err := structOffsets(layout, fields)
	if err != nil {
		return 0, fmt.Errorf("ads: struct size: %w", err)
	}
	return size, nil
}

// EncodeStructValue encodes values to a wire image
// under the given layout. Inverse: DecodeStructValue.
// BIGTYPE fields encode from the field spec's Value.
func EncodeStructValue(layout StructLayout, fields []StructField, values []any) ([]byte, error) {
	if len(fields) != len(values) {
		return nil, fmt.Errorf("ads: struct encode: %d fields but %d values", len(fields), len(values))
	}
	offsets, size, _, err := structOffsets(layout, fields)
	if err != nil {
		return nil, fmt.Errorf("ads: struct encode: %w", err)
	}
	out := make([]byte, size)
	for i, f := range fields {
		var b []byte
		var err error
		if f.DataType == BIGTYPE {
			b, err = encodeBigTypeField(layout, f)
		} else {
			b, err = RpcEncodeParam(f.DataType, f.Size, values[i])
		}
		if err != nil {
			return nil, fmt.Errorf("ads: struct encode: field %d (%s): %w", i, f.Name, err)
		}
		n, err := structFieldSize(layout, f)
		if err != nil {
			return nil, fmt.Errorf("ads: struct encode: field %d (%s): %w", i, f.Name, err)
		}
		if len(b) != n {
			return nil, fmt.Errorf("ads: struct encode: field %d (%s) encoded to %d bytes, want %d",
				i, f.Name, len(b), n)
		}
		copy(out[offsets[i]:], b)
	}
	return out, nil
}

// encodeBigTypeField encodes a BIGTYPE field's value:
// nested fields recurse, a raw image is copied.
func encodeBigTypeField(layout StructLayout, f StructField) ([]byte, error) {
	switch v := f.Value.(type) {
	case []StructField:
		return EncodeStructValue(layout, v, FieldValues(v))
	case []byte:
		out := make([]byte, len(v))
		copy(out, v)
		return out, nil
	default:
		return nil, fmt.Errorf("BIGTYPE needs a []StructField or []byte value, got %T", f.Value)
	}
}

// DecodeStructValue decodes a STRUCT image under the
// given layout; padding gaps and trailing pad are skipped.
// A nested BIGTYPE field decodes to []StructField with
// values set; a raw one decodes to a []byte copy.
func DecodeStructValue(layout StructLayout, fields []StructField, data []byte) ([]any, error) {
	offsets, size, _, err := structOffsets(layout, fields)
	if err != nil {
		return nil, fmt.Errorf("ads: struct decode: %w", err)
	}
	if len(data) < size {
		return nil, fmt.Errorf("ads: struct decode: image is %d bytes, layout needs %d", len(data), size)
	}
	out := make([]any, 0, len(fields))
	for i, f := range fields {
		n, err := structFieldSize(layout, f)
		if err != nil {
			return nil, fmt.Errorf("ads: struct decode: field %d (%s): %w", i, f.Name, err)
		}
		slice := data[offsets[i] : offsets[i]+n]
		v, err := decodeBigTypeOrParam(layout, f, slice)
		if err != nil {
			return nil, fmt.Errorf("ads: struct decode: field %d (%s): %w", i, f.Name, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// decodeBigTypeOrParam decodes one field: nested BIGTYPE
// fields recurse, raw ones copy, the rest use the RPC
// parameter codec.
func decodeBigTypeOrParam(layout StructLayout, f StructField, data []byte) (any, error) {
	if f.DataType == BIGTYPE {
		nested, ok := f.Value.([]StructField)
		if !ok {
			out := make([]byte, len(data))
			copy(out, data)
			return out, nil
		}
		vals, err := DecodeStructValue(layout, nested, data)
		if err != nil {
			return nil, err
		}
		outFields := make([]StructField, len(nested))
		for j := range nested {
			outFields[j] = nested[j]
			outFields[j].Value = vals[j]
		}
		return outFields, nil
	}
	return RpcDecodeParam(f.DataType, data)
}
