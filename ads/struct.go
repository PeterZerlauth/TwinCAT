package ads

import "fmt"

// Struct support (phase 3, user priority 2026-12-23). Real TwinCAT reports a
// STRUCT as BIGTYPE (0x41) — the value is the struct's memory image — and
// AdsLib reaches individual members through flattened names (MAIN.st.field).
// StructField and EncodeStructValue/DecodeStructValue add the typed
// whole-struct counterpart: a STRUCT is described by its field layout
// (name, data type, and for STRING/WSTRING the buffer size), and its wire
// image is the packed little-endian concatenation of the fields' encodings,
// in declaration order.
//
// The layout is PACKED — there is no alignment padding between fields. That
// is a server-defined convention (like the RPC wire format and write-by-name
// 0xF004): the Go server lays structs out packed and the Go client reads them
// back with the same layout declaration, so the two always agree. A real
// TwinCAT target may pad for alignment; matching that would require the
// target's type definition, which the symbol table does not carry.
//
// Fields may be any fixed-size type or STRING/WSTRING (the latter with an
// explicit buffer Size). BIGTYPE (nested structs/arrays) and VOID fields are
// rejected — nested composition is future work; single-member access to a
// nested member stays available through flattened name.field symbols.

// StructField declares one field of a PLC STRUCT. Name is for diagnostics
// and for correspondence with the decoded values (fields[i].Name is
// values[i]); it is not carried on the wire. DataType is the field's
// ADSDATATYPEID. Size is the wire size for the variable-size types — for
// STRING/WSTRING the whole NUL-terminated PLC buffer — and is ignored for
// fixed-size types. Value carries the field's native Go value on the
// write/registration side (the Field/StringField/WStringField constructors
// set it); the read side ignores it and fills values from the wire.
type StructField struct {
	Name     string
	DataType uint32
	Size     int
	Value    any
}

// Field declares a fixed-size struct field carrying value — the native Go
// type of dataType (see ads.EncodeValue / RpcEncodeParam). It is the building
// block of the variadic struct APIs (server.AddStructSymbol,
// client.ReadStruct/WriteStruct):
//
//	s.AddStructSymbol("MAIN.player",
//		ads.Field("Health", ads.DTDInt, int32(100)),
//		ads.StringField("Name", 32, "hero"),
//		ads.Field("Speed", ads.DTReal, float32(3.5)))
//
// Size is left to the wire-size table (fixed-size types ignore it); use
// StringField/WStringField for STRING/WSTRING, which need a buffer size.
func Field(name string, dataType uint32, value any) StructField {
	return StructField{Name: name, DataType: dataType, Value: value}
}

// StringField declares a STRING struct field of the given wire buffer size
// (the whole NUL-terminated PLC buffer, ≥ 1) carrying value. See Field for the
// variadic struct API example.
func StringField(name string, size int, value string) StructField {
	return StructField{Name: name, DataType: DTString, Size: size, Value: value}
}

// WStringField declares a WSTRING struct field of the given wire buffer size
// (the whole NUL-terminated UTF-16 PLC buffer, even and ≥ 2) carrying value.
// See Field for the variadic struct API example.
func WStringField(name string, size int, value string) StructField {
	return StructField{Name: name, DataType: DTWString, Size: size, Value: value}
}

// FieldValues extracts each field's Value, in order — the values slice that
// pairs with fields for ads.EncodeStructValue. The variadic struct APIs use
// it to turn a field-centric declaration into the (fields, values) pair the
// encoder takes.
func FieldValues(fields []StructField) []any {
	values := make([]any, len(fields))
	for i, f := range fields {
		values[i] = f.Value
	}
	return values
}

// StructFieldSize returns the wire size of one struct field: the natural
// size for a fixed-size type, Size for STRING/WSTRING (which must be a valid
// buffer size — ≥ 1 for STRING, even and ≥ 2 for WSTRING). BIGTYPE, VOID and
// unknown types have no fixed size here and return false.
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

// EncodeStructValue encodes values as a packed STRUCT image: one field per
// value, in declaration order, each encoded with RpcEncodeParam (fixed-size
// types via EncodeValue, STRING/WSTRING via the PLC buffer codecs). The
// values slice must match the fields slice one-to-one. The result is the
// exact wire image of the struct.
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

// DecodeStructValue decodes a packed STRUCT image into its field values — the
// exact inverse of EncodeStructValue. The image must be exactly the struct's
// declared size (the sum of the field sizes); fields[i] decodes to values[i].
// An empty field list with an empty image yields an empty slice.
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
