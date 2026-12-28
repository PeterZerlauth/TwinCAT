package ads

import (
	"encoding/binary"
	"fmt"
)

// DataType entry flags (AdsDataTypeFlags, TwinCAT.Ads).
// They gate optional trailing sections in the wire entry.
const (
	DTFlagBitType      uint32 = 1 << 5  // field is a bit
	DTFlagProperty     uint32 = 1 << 6  // field is a property
	DTFlagGUID         uint32 = 1 << 7  // 16-byte GUID section
	DTFlagCopyMask     uint32 = 1 << 9  // copy mask section
	DTFlagMethods      uint32 = 1 << 11 // RPC method section
	DTFlagAttributes   uint32 = 1 << 12 // attribute section
	DTFlagEnum         uint32 = 1 << 13 // enum values section
	DTFlagStatic       uint32 = 1 << 17 // field is static
	DTFlagSoftProtect  uint32 = 1 << 18 // software protection
	DTFlagAnySizeArray uint32 = 1 << 20 // array of any size
	DTFlagRefactor     uint32 = 1 << 24 // refactor info chain
	DTFlagDeRef        uint32 = 1 << 28 // de-ref info section
	DTFlagExtEnum      uint32 = 1 << 29 // extended enum section
	DTFlagExtFlags     uint32 = 1 << 31 // trailing extended flags
)

// Wire limits mirrored from TwinCAT.Ads parsing guards.
const (
	dtHeaderSize  = 42  // fixed header before strings
	dtMinEntry    = 45  // header + three NUL terminators
	dtMaxDepth    = 100 // sub-entry nesting limit
	dtMaxSections = 16  // sections we may skip per entry
)

// DTMinMarshalSize is the minimal entry footprint a chunk
// packer reserves room for (C# MinMarshalSize lookahead).
const DTMinMarshalSize = dtHeaderSize

// DataTypeArrayDim is one array dimension
// (AdsDataTypeArrayInfo on the wire).
type DataTypeArrayDim struct {
	LowerBound int32
	Elements   int32
}

// DataTypeEnumValue is one named enum value; Value holds
// the raw Size-byte image of the enumerator.
type DataTypeEnumValue struct {
	Name  string
	Value []byte
}

// DataTypeAttribute is a PLC attribute name/value pair.
type DataTypeAttribute struct {
	Name  string
	Value string
}

// DataTypeEntry describes one named PLC data type (the
// 0xF00E SYM_DT_UPLOAD wire format, AdsDataTypeEntry).
// Name and TypeName are the wire entryName / typeName
// fields: for a type root they are usually equal, for a
// struct field they are the field name and its type name.
type DataTypeEntry struct {
	EntryLength uint32
	Version     uint32
	HashValue   uint32
	TypeHash    uint32
	// Size is the type size in bytes; it also sizes each
	// enum value image.
	Size       uint32
	Offset     uint32
	BaseTypeId uint32
	Flags      uint32
	Name       string
	TypeName   string
	Comment    string
	ArrayDim   []DataTypeArrayDim
	SubEntries []DataTypeEntry
	Attributes []DataTypeAttribute
	EnumValues []DataTypeEnumValue
}

// ParseDataTypeEntries decodes a data type blob (0xF00E).
// Entries chain by entryLength; optional sections are
// skipped unless understood (attributes, enums).
func ParseDataTypeEntries(blob []byte) ([]DataTypeEntry, error) {
	var out []DataTypeEntry
	rest := blob
	for len(rest) > 0 {
		e, n, err := parseDataTypeEntry(rest, 0)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
		rest = rest[n:]
	}
	return out, nil
}

// parseDataTypeEntry decodes one entry (and its sub-entries)
// from the front of b; depth guards the nesting limit.
func parseDataTypeEntry(b []byte, depth int) (DataTypeEntry, int, error) {
	var e DataTypeEntry
	if len(b) < dtMinEntry {
		return e, 0, fmt.Errorf("ads: data type entry truncated: %d bytes", len(b))
	}
	u32 := func(off int) uint32 {
		return binary.LittleEndian.Uint32(b[off:])
	}
	u16 := func(off int) uint16 {
		return binary.LittleEndian.Uint16(b[off:])
	}
	e.EntryLength = u32(0)
	if e.EntryLength < dtMinEntry || int(e.EntryLength) > len(b) {
		return e, 0, fmt.Errorf("ads: bad data type entry length %d", e.EntryLength)
	}
	e.Version = u32(4)
	e.HashValue = u32(8)
	e.TypeHash = u32(12)
	e.Size = u32(16)
	e.Offset = u32(20)
	e.BaseTypeId = u32(24)
	e.Flags = u32(28)
	nameLen, typeLen, commentLen := int(u16(32)), int(u16(34)), int(u16(36))
	arrayDim, subCount := int(u16(38)), int(u16(40))
	pos := dtHeaderSize

	var err error
	e.Name, pos, err = dtReadString(b, pos, nameLen)
	if err != nil {
		return e, 0, err
	}
	e.TypeName, pos, err = dtReadString(b, pos, typeLen)
	if err != nil {
		return e, 0, err
	}
	e.Comment, pos, err = dtReadString(b, pos, commentLen)
	if err != nil {
		return e, 0, err
	}

	// Array dimensions: i32 lower bound + i32 elements.
	if arrayDim > 0 {
		if arrayDim*8 > len(b)-pos {
			return e, 0, fmt.Errorf("ads: data type array dims truncated")
		}
		e.ArrayDim = make([]DataTypeArrayDim, 0, arrayDim)
		for i := 0; i < arrayDim; i++ {
			e.ArrayDim = append(e.ArrayDim, DataTypeArrayDim{
				LowerBound: int32(u32(pos + i*8)),
				Elements:   int32(u32(pos + i*8 + 4)),
			})
		}
		pos += arrayDim * 8
	}

	// Sub-entries are self-delimiting; the declared count
	// must match exactly (we parse strictly).
	subs, n, err := parseSubEntries(b[pos:], subCount, depth)
	if err != nil {
		return e, 0, err
	}
	e.SubEntries = subs
	pos += n

	// Optional trailing sections, gated by flag bits and in
	// the fixed wire order of TwinCAT.Ads. Sections we do
	// not model (refactor, de-ref, extended flags) may
	// trail opaque; the entry length keeps the chain safe.
	pos, err = parseDTSections(&e, b, pos)
	if err != nil {
		return e, 0, err
	}
	if pos > int(e.EntryLength) {
		return e, 0, fmt.Errorf(
			"ads: data type %q sections end at %d, entry length %d",
			e.Name, pos, e.EntryLength)
	}
	return e, int(e.EntryLength), nil
}

// parseSubEntries decodes count sub-entries (AdsFieldEntry
// shares the root layout) from the front of b.
func parseSubEntries(b []byte, count, depth int) ([]DataTypeEntry, int, error) {
	if count == 0 {
		return nil, 0, nil
	}
	if depth >= dtMaxDepth {
		return nil, 0, fmt.Errorf("ads: data type nesting over %d", dtMaxDepth)
	}
	subs := make([]DataTypeEntry, 0, count)
	off := 0
	for i := 0; i < count; i++ {
		e, n, err := parseDataTypeEntry(b[off:], depth+1)
		if err != nil {
			return nil, 0, err
		}
		subs = append(subs, e)
		off += n
	}
	return subs, off, nil
}

// parseDTSections walks the flag-gated optional sections of
// one entry, from pos to entryLength.
func parseDTSections(e *DataTypeEntry, b []byte, pos int) (int, error) {
	sections := 0
	for pos < int(e.EntryLength) {
		if sections++; sections > dtMaxSections {
			return 0, fmt.Errorf("ads: data type %q too many sections", e.Name)
		}
		switch {
		case e.Flags&DTFlagGUID != 0:
			if pos+16 > len(b) {
				return 0, fmt.Errorf("ads: GUID truncated")
			}
			pos += 16
		case e.Flags&DTFlagCopyMask != 0:
			if pos+int(e.Size) > len(b) {
				return 0, fmt.Errorf("ads: copy mask truncated")
			}
			pos += int(e.Size)
		case e.Flags&DTFlagMethods != 0:
			n, err := skipDTMethods(e, b[pos:])
			if err != nil {
				return 0, err
			}
			// Methods are not modelled; later sections are
			// unreachable for us, so stop here.
			return pos + n, nil
		case e.Flags&DTFlagAttributes != 0:
			var attrs []DataTypeAttribute
			var err error
			pos, attrs, err = parseDTAttributes(b, pos)
			if err != nil {
				return 0, err
			}
			e.Attributes = attrs
		case e.Flags&DTFlagEnum != 0:
			var vals []DataTypeEnumValue
			var err error
			pos, vals, err = parseDTEnumValues(e, b, pos)
			if err != nil {
				return 0, err
			}
			e.EnumValues = vals
			// The enum section is the last one we model;
			// everything after it stays opaque.
			return pos, nil
		default:
			return pos, nil // unknown sections end the walk
		}
	}
	return pos, nil
}

// skipDTMethods consumes the RPC method section, returning
// its byte size. Each method entry self-delimits with a
// leading u32 length.
func skipDTMethods(e *DataTypeEntry, b []byte) (int, error) {
	if len(b) < 2 {
		return 0, fmt.Errorf("ads: method count truncated")
	}
	count := int(binary.LittleEndian.Uint16(b))
	off := 2
	for i := 0; i < count; i++ {
		if off+4 > len(b) {
			return 0, fmt.Errorf("ads: method entry truncated")
		}
		n := int(binary.LittleEndian.Uint32(b[off:]))
		if n < 4 || off+n > len(b) {
			return 0, fmt.Errorf("ads: bad method entry length %d", n)
		}
		off += n
	}
	return off, nil
}

// parseDTAttributes decodes the attribute section: a u16
// count, then per attribute two u8 lengths (name, value)
// followed by the name and value NUL strings.
// Shared by data type and symbol entries (AdsAttributeEntry).
func parseDTAttributes(b []byte, pos int) (int, []DataTypeAttribute, error) {
	if pos+2 > len(b) {
		return 0, nil, fmt.Errorf("ads: attribute count truncated")
	}
	count := int(binary.LittleEndian.Uint16(b[pos:]))
	pos += 2
	attrs := make([]DataTypeAttribute, 0, count)
	for i := 0; i < count; i++ {
		if pos+2 > len(b) {
			return 0, nil, fmt.Errorf("ads: attribute lengths truncated")
		}
		var a DataTypeAttribute
		nameLen, valueLen := int(b[pos]), int(b[pos+1])
		pos += 2
		var err error
		a.Name, pos, err = dtReadString(b, pos, nameLen)
		if err != nil {
			return 0, nil, err
		}
		a.Value, pos, err = dtReadString(b, pos, valueLen)
		if err != nil {
			return 0, nil, err
		}
		attrs = append(attrs, a)
	}
	return pos, attrs, nil
}

// parseDTEnumValues decodes the enum section: a u16 count,
// then u8-name + Size-byte value images.
func parseDTEnumValues(e *DataTypeEntry, b []byte, pos int) (int, []DataTypeEnumValue, error) {
	if pos+2 > len(b) {
		return 0, nil, fmt.Errorf("ads: enum count truncated")
	}
	count := int(binary.LittleEndian.Uint16(b[pos:]))
	pos += 2
	vals := make([]DataTypeEnumValue, 0, count)
	for i := 0; i < count; i++ {
		name, next, err := dtReadU8String(b, pos)
		if err != nil {
			return 0, nil, err
		}
		if next+int(e.Size) > len(b) {
			return 0, nil, fmt.Errorf("ads: enum value truncated")
		}
		vals = append(vals, DataTypeEnumValue{
			Name:  name,
			Value: append([]byte(nil), b[next:next+int(e.Size)]...),
		})
		pos = next + int(e.Size)
	}
	return pos, vals, nil
}

// dtReadString reads a NUL-terminated string of the given
// content length at pos; it returns the new cursor.
func dtReadString(b []byte, pos, length int) (string, int, error) {
	if length < 0 || pos+length >= len(b) {
		return "", 0, fmt.Errorf("ads: string length %d truncated", length)
	}
	if b[pos+length] != 0 {
		return "", 0, fmt.Errorf("ads: string not NUL-terminated")
	}
	return string(b[pos : pos+length]), pos + length + 1, nil
}

// dtReadU8String reads a u8-length-prefixed NUL-terminated
// string at pos; it returns the new cursor.
func dtReadU8String(b []byte, pos int) (string, int, error) {
	if pos >= len(b) {
		return "", 0, fmt.Errorf("ads: string length truncated")
	}
	return dtReadString(b, pos+1, int(b[pos]))
}

// DataTypeEntrySize returns the wire size of e.
func DataTypeEntrySize(e DataTypeEntry) int {
	// Root strings: bytes + NUL; the u16 lengths live in
	// the header only.
	n := dtHeaderSize +
		len(e.Name) + 1 + len(e.TypeName) + 1 + len(e.Comment) + 1 +
		len(e.ArrayDim)*8
	for _, s := range e.SubEntries {
		n += DataTypeEntrySize(s)
	}
	if e.Flags&DTFlagGUID != 0 {
		n += 16
	}
	if e.Flags&DTFlagCopyMask != 0 {
		n += int(e.Size)
	}
	if e.Flags&DTFlagAttributes != 0 {
		n += 2
		for _, a := range e.Attributes {
			n += 2 + (len(a.Name) + 1) + (len(a.Value) + 1)
		}
	}
	if e.Flags&DTFlagEnum != 0 {
		n += 2
		for i := range e.EnumValues {
			n += 1 + len(e.EnumValues[i].Name) + 1 + int(e.Size)
		}
	}
	return n
}

// AppendDataTypeEntry appends the wire encoding of e to dst.
// The entryLength field is computed, not taken from e.
// The optional sections written match DataTypeEntrySize.
func AppendDataTypeEntry(dst []byte, e DataTypeEntry) []byte {
	dst = appendDTU32(dst, uint32(DataTypeEntrySize(e)))
	dst = appendDTU32(dst, e.Version)
	dst = appendDTU32(dst, e.HashValue)
	dst = appendDTU32(dst, e.TypeHash)
	dst = appendDTU32(dst, e.Size)
	dst = appendDTU32(dst, e.Offset)
	dst = appendDTU32(dst, e.BaseTypeId)
	dst = appendDTU32(dst, e.Flags)
	dst = appendDTU16(dst, uint16(len(e.Name)))
	dst = appendDTU16(dst, uint16(len(e.TypeName)))
	dst = appendDTU16(dst, uint16(len(e.Comment)))
	dst = appendDTU16(dst, uint16(len(e.ArrayDim)))
	dst = appendDTU16(dst, uint16(len(e.SubEntries)))
	dst = appendDTString(dst, e.Name)
	dst = appendDTString(dst, e.TypeName)
	dst = appendDTString(dst, e.Comment)
	for _, d := range e.ArrayDim {
		dst = appendDTU32(dst, uint32(d.LowerBound))
		dst = appendDTU32(dst, uint32(d.Elements))
	}
	for _, s := range e.SubEntries {
		dst = AppendDataTypeEntry(dst, s)
	}
	if e.Flags&DTFlagGUID != 0 {
		dst = appendZeros(dst, 16)
	}
	if e.Flags&DTFlagCopyMask != 0 {
		dst = appendZeros(dst, int(e.Size))
	}
	if e.Flags&DTFlagAttributes != 0 {
		dst = appendDTU16(dst, uint16(len(e.Attributes)))
		for _, a := range e.Attributes {
			dst = append(dst, byte(len(a.Name)), byte(len(a.Value)))
			dst = appendDTString(dst, a.Name)
			dst = appendDTString(dst, a.Value)
		}
	}
	if e.Flags&DTFlagEnum != 0 {
		dst = appendDTU16(dst, uint16(len(e.EnumValues)))
		for _, v := range e.EnumValues {
			dst = appendDTU8String(dst, v.Name)
			dst = append(dst, v.Value...)
			if n := len(v.Value); n < int(e.Size) {
				dst = appendZeros(dst, int(e.Size)-n)
			}
		}
	}
	return dst
}

// EncodeDataTypeEntry renders one data type entry.
func EncodeDataTypeEntry(e DataTypeEntry) []byte {
	return AppendDataTypeEntry(make([]byte, 0, DataTypeEntrySize(e)), e)
}

// EncodeDataTypeEntries concatenates encoded entries; this
// is the 0xF00E data type upload blob format.
func EncodeDataTypeEntries(entries []DataTypeEntry) []byte {
	total := 0
	for _, e := range entries {
		total += DataTypeEntrySize(e)
	}
	blob := make([]byte, 0, total)
	for _, e := range entries {
		blob = AppendDataTypeEntry(blob, e)
	}
	return blob
}

func appendDTU32(dst []byte, v uint32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	return append(dst, b[:]...)
}

func appendDTU16(dst []byte, v uint16) []byte {
	var b [2]byte
	binary.LittleEndian.PutUint16(b[:], v)
	return append(dst, b[:]...)
}

// appendDTString writes a NUL-terminated string; its u16
// length lives in the entry header, not inline.
func appendDTString(dst []byte, s string) []byte {
	dst = append(dst, s...)
	return append(dst, 0)
}

// appendDTU8String writes a u8-length-prefixed NUL string.
func appendDTU8String(dst []byte, s string) []byte {
	dst = append(dst, byte(len(s)))
	dst = append(dst, s...)
	return append(dst, 0)
}

// appendZeros appends n zero bytes.
func appendZeros(dst []byte, n int) []byte {
	for i := 0; i < n; i++ {
		dst = append(dst, 0)
	}
	return dst
}
