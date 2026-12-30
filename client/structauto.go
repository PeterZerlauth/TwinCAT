package client

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// PLC-driven struct decoding: the symbol's PLC type name
// selects a root entry from the server's 0xF00E registry;
// members decode at their wire offsets (C# semantics).

// StructMember is one named member of a ReadStructAuto
// decode. Value is a Go value per the member's ADS type;
// nested structs are []StructMember, arrays []any, enums
// decode as their raw integer.
type StructMember struct {
	Name  string
	Value any
}

// autoStructMaxDepth bounds nested struct recursion.
const autoStructMaxDepth = 32

// ReadStructAuto reads a struct symbol and decodes it
// from the server's data type registry (0xF00E): no field
// spec needed. Members decode at their wire offsets; the
// registry is re-read on every call.
func (c *Client) ReadStructAuto(name string) ([]StructMember, error) {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return nil, err
	}
	if entry.DataType != symbol.BIGTYPE {
		return nil, fmt.Errorf("client.ReadStructAuto: %s is %s (0x%X), not a BIGTYPE struct",
			name, symbol.DataTypeName(entry.DataType), entry.DataType)
	}
	handle, err := c.CreateHandle(name)
	if err != nil {
		return nil, err
	}
	image, err := c.ReadByHandle(handle, entry.Size)
	if err != nil {
		return nil, err
	}
	types, err := c.ListDataTypes()
	if err != nil {
		return nil, err
	}
	root := findDataType(types, entry.Type)
	if root == nil {
		return nil, fmt.Errorf("client.ReadStructAuto: type %q of %s is not in the server's data type registry",
			entry.Type, name)
	}
	return decodeStructMembers(root, image, 0, types, 0)
}

// WriteStructAuto encodes members and writes the struct
// image by handle. Members match registry entries by
// name; every other byte is written as zero — unmentioned
// members, padding, and a function block's implicit
// prologue (real PLC: FB_RealtcRpc's member sits at
// offset 8 of 16). Writing an FB member can therefore
// clobber the instance; read-modify-write if needed.
// Nested structs are []StructMember, arrays []any.
func (c *Client) WriteStructAuto(name string, members []StructMember) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	if entry.DataType != symbol.BIGTYPE {
		return fmt.Errorf("client.WriteStructAuto: %s is %s (0x%X), not a BIGTYPE struct",
			name, symbol.DataTypeName(entry.DataType), entry.DataType)
	}
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	types, err := c.ListDataTypes()
	if err != nil {
		return err
	}
	root := findDataType(types, entry.Type)
	if root == nil {
		return fmt.Errorf("client.WriteStructAuto: type %q of %s is not in the server's data type registry",
			entry.Type, name)
	}
	image := make([]byte, entry.Size)
	if err := encodeStructMembers(root, image, 0, members, types, 0); err != nil {
		return err
	}
	return c.WriteByHandle(handle, image)
}

// findDataType looks a type up in the registry by name or
// type name; nil when absent.
func findDataType(types []symbol.DataTypeEntry, name string) *symbol.DataTypeEntry {
	for i := range types {
		if types[i].Name == name || types[i].TypeName == name {
			return &types[i]
		}
	}
	return nil
}

// decodeStructMembers decodes a struct's members from
// image at base, trusting each member's wire offset.
func decodeStructMembers(root *symbol.DataTypeEntry, image []byte, base uint32,
	types []symbol.DataTypeEntry, depth int,
) ([]StructMember, error) {
	if depth > autoStructMaxDepth {
		return nil, fmt.Errorf("client: struct nesting deeper than %d levels", autoStructMaxDepth)
	}
	var out []StructMember
	for _, sub := range root.SubEntries {
		off := base + sub.Offset
		end := off + sub.Size
		if uint64(end) > uint64(len(image)) {
			return nil, fmt.Errorf("client: member %q: offset %d + size %d exceeds the %d-byte image",
				sub.Name, off, sub.Size, len(image))
		}
		v, err := decodeAutoMember(sub, image[off:end], types, depth)
		if err != nil {
			return nil, fmt.Errorf("client: member %q: %w", sub.Name, err)
		}
		out = append(out, StructMember{Name: sub.Name, Value: v})
	}
	return out, nil
}

// decodeAutoMember decodes one member's image slice:
// array, nested struct or primitive per the type entry.
func decodeAutoMember(sub symbol.DataTypeEntry, data []byte, types []symbol.DataTypeEntry, depth int) (any, error) {
	if len(sub.ArrayDim) > 0 {
		return decodeAutoArray(sub, data, types, depth)
	}
	if sub.BaseTypeId == symbol.BIGTYPE {
		nested := findDataType(types, sub.TypeName)
		if nested == nil {
			return nil, fmt.Errorf("type %q is not in the server's data type registry", sub.TypeName)
		}
		return decodeStructMembers(nested, data, 0, types, depth+1)
	}
	return symbol.DecodeValue(sub.BaseTypeId, data)
}

// decodeAutoArray decodes an array member: primitive or
// string elements at their stride, struct elements recurse.
func decodeAutoArray(sub symbol.DataTypeEntry, data []byte, types []symbol.DataTypeEntry, depth int) (any, error) {
	total, stride, err := autoArrayShape(sub)
	if err != nil {
		return nil, err
	}
	if sub.BaseTypeId == symbol.BIGTYPE {
		nested := findDataType(types, sub.TypeName)
		if nested == nil {
			return nil, fmt.Errorf("type %q is not in the server's data type registry", sub.TypeName)
		}
		out := make([]any, 0, total)
		for i := 0; i < total; i++ {
			el, err := decodeStructMembers(nested, data[i*stride:(i+1)*stride], 0, types, depth+1)
			if err != nil {
				return nil, fmt.Errorf("element %d: %w", i, err)
			}
			out = append(out, el)
		}
		return out, nil
	}
	switch sub.BaseTypeId {
	case symbol.STRING, symbol.WSTRING:
		out := make([]any, 0, total)
		for i := 0; i < total; i++ {
			s, err := symbol.DecodeValue(sub.BaseTypeId, data[i*stride:(i+1)*stride])
			if err != nil {
				return nil, fmt.Errorf("element %d: %w", i, err)
			}
			out = append(out, s)
		}
		return out, nil
	}
	if _, ok := symbol.ArrayElemSize(sub.BaseTypeId); !ok {
		return nil, fmt.Errorf("array element type 0x%X has no fixed size", sub.BaseTypeId)
	}
	return symbol.DecodeArrayValue(sub.BaseTypeId, data)
}

// autoArrayShape returns an array's element count and
// stride from its dimensions and total size.
func autoArrayShape(sub symbol.DataTypeEntry) (total, stride int, err error) {
	n := int64(1)
	for _, d := range sub.ArrayDim {
		if d.Elements <= 0 {
			return 0, 0, fmt.Errorf("array dimension has %d elements", d.Elements)
		}
		n *= int64(d.Elements)
	}
	if n <= 0 || sub.Size == 0 || uint64(sub.Size)%uint64(n) != 0 {
		return 0, 0, fmt.Errorf("array element size unknown (%d bytes / %d elements)", sub.Size, n)
	}
	stride = int(sub.Size) / int(n)
	if stride <= 0 {
		return 0, 0, fmt.Errorf("array element size unknown (%d bytes / %d elements)", sub.Size, n)
	}
	return int(n), stride, nil
}

// encodeStructMembers encodes members into image at base,
// matching registry entries by name; entries without a
// member keep their zero image.
func encodeStructMembers(root *symbol.DataTypeEntry, image []byte, base uint32, members []StructMember,
	types []symbol.DataTypeEntry, depth int,
) error {
	if depth > autoStructMaxDepth {
		return fmt.Errorf("client: struct nesting deeper than %d levels", autoStructMaxDepth)
	}
	for _, m := range members {
		sub := findSubEntry(root, m.Name)
		if sub == nil {
			return fmt.Errorf("client: member %q is not in type %q", m.Name, root.Name)
		}
		off := base + sub.Offset
		end := off + sub.Size
		if uint64(end) > uint64(len(image)) {
			return fmt.Errorf("client: member %q: offset %d + size %d exceeds the %d-byte image",
				m.Name, off, sub.Size, len(image))
		}
		if err := encodeAutoMember(*sub, image[off:end], m.Value, types, depth); err != nil {
			return fmt.Errorf("client: member %q: %w", m.Name, err)
		}
	}
	return nil
}

// findSubEntry returns the struct's member entry by name.
func findSubEntry(root *symbol.DataTypeEntry, name string) *symbol.DataTypeEntry {
	for i := range root.SubEntries {
		if root.SubEntries[i].Name == name {
			return &root.SubEntries[i]
		}
	}
	return nil
}

// encodeAutoMember encodes one member value into its
// image slice at offset 0.
func encodeAutoMember(sub symbol.DataTypeEntry, data []byte, v any, types []symbol.DataTypeEntry, depth int) error {
	if len(sub.ArrayDim) > 0 {
		return encodeAutoArray(sub, data, v, types, depth)
	}
	if sub.BaseTypeId == symbol.BIGTYPE {
		nested := findDataType(types, sub.TypeName)
		if nested == nil {
			return fmt.Errorf("type %q is not in the server's data type registry", sub.TypeName)
		}
		mems, ok := v.([]StructMember)
		if !ok {
			return fmt.Errorf("nested struct member needs []client.StructMember, got %T", v)
		}
		return encodeStructMembers(nested, data, 0, mems, types, depth+1)
	}
	return encodeAutoScalar(sub, data, v)
}

// encodeAutoArray encodes []any elements into the array
// image at their stride; fixed element counts only.
func encodeAutoArray(sub symbol.DataTypeEntry, data []byte, v any, types []symbol.DataTypeEntry, depth int) error {
	values, ok := v.([]any)
	if !ok {
		return fmt.Errorf("array member needs []any, got %T", v)
	}
	total, stride, err := autoArrayShape(sub)
	if err != nil {
		return err
	}
	if len(values) != total {
		return fmt.Errorf("array needs %d elements, got %d", total, len(values))
	}
	if sub.BaseTypeId == symbol.BIGTYPE {
		nested := findDataType(types, sub.TypeName)
		if nested == nil {
			return fmt.Errorf("type %q is not in the server's data type registry", sub.TypeName)
		}
		for i, el := range values {
			mems, ok := el.([]StructMember)
			if !ok {
				return fmt.Errorf("element %d: nested struct needs []client.StructMember, got %T", i, el)
			}
			if err := encodeStructMembers(nested, data[i*stride:(i+1)*stride], 0, mems, types, depth+1); err != nil {
				return fmt.Errorf("element %d: %w", i, err)
			}
		}
		return nil
	}
	for i, el := range values {
		if err := encodeAutoScalar(sub, data[i*stride:(i+1)*stride], el); err != nil {
			return fmt.Errorf("element %d: %w", i, err)
		}
	}
	return nil
}

// encodeAutoScalar encodes a primitive member value;
// STRING/WSTRING take their buffer size from the entry.
func encodeAutoScalar(sub symbol.DataTypeEntry, data []byte, v any) error {
	var b []byte
	var err error
	switch sub.BaseTypeId {
	case symbol.STRING:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("STRING member needs a string, got %T", v)
		}
		b, err = symbol.EncodePlcString(s, int(sub.Size))
	case symbol.WSTRING:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("WSTRING member needs a string, got %T", v)
		}
		b, err = symbol.EncodePlcWString(s, int(sub.Size))
	default:
		b, err = symbol.EncodeValue(sub.BaseTypeId, v)
	}
	if err != nil {
		return err
	}
	if len(b) != len(data) {
		return fmt.Errorf("value encodes to %d bytes, the member holds %d", len(b), len(data))
	}
	copy(data, b)
	return nil
}
