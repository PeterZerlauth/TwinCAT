package symbol

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Symbol data type codes (ADSDATATYPEID table).
// BOOL is 0x21 (ADST_BIT); there is no code 0x01.
const (
	VOID    uint32 = 0x00
	INT     uint32 = 0x02 // INT16
	DINT    uint32 = 0x03 // INT32
	REAL    uint32 = 0x04 // REAL32
	LREAL   uint32 = 0x05 // REAL64
	SINT    uint32 = 0x10 // SINT (INT8)
	BYTE    uint32 = 0x11 // BYTE (UINT8)
	WORD    uint32 = 0x12 // WORD (UINT16)
	DWORD   uint32 = 0x13 // DWORD (UINT32)
	LINT    uint32 = 0x14 // LINT (INT64)
	LWORD   uint32 = 0x15 // LWORD (UINT64)
	STRING  uint32 = 0x1E // STRING
	WSTRING uint32 = 0x1F // WSTRING
	BOOL    uint32 = 0x21 // BOOL (ADST_BIT)
	BIGTYPE uint32 = 0x41 // struct / array / user-defined type
)

// Symbol entry flags (AdsDef.h: ADSSYMBOLFLAG_*).
// They gate optional trailing sections (AdsSymbolEntry).
const (
	SymFlagPersistent    = uint32(1 << 0)
	SymFlagBitValue      = uint32(1 << 1)
	SymFlagReferenceTo   = uint32(1 << 2)
	SymFlagTypeGuid      = uint32(1 << 3)
	SymFlagTcComIfacePtr = uint32(1 << 4)
	SymFlagReadOnly      = uint32(1 << 5)
	SymFlagAttributes    = uint32(1 << 12) // 0x1000: attribute section
	SymFlagExtendedFlags = uint32(1 << 15) // 0x8000: extended flags u32
)

// DataTypeName renders a type code as its PLC name.
// Unknown codes render as "0x%02X".
func DataTypeName(dt uint32) string {
	switch dt {
	case VOID:
		return "VOID"
	case INT:
		return "INT"
	case DINT:
		return "DINT"
	case REAL:
		return "REAL"
	case LREAL:
		return "LREAL"
	case SINT:
		return "SINT"
	case BYTE:
		return "BYTE"
	case WORD:
		return "WORD"
	case DWORD:
		return "DWORD"
	case LINT:
		return "LINT"
	case LWORD:
		return "LWORD"
	case STRING:
		return "STRING"
	case WSTRING:
		return "WSTRING"
	case BOOL:
		return "BOOL"
	case BIGTYPE:
		return "BIGTYPE"
	default:
		return fmt.Sprintf("0x%02X", dt)
	}
}

// symHeaderSize is the AdsSymbolEntry header size:
// 6 x u32 + 3 x u16 = 30 bytes.
const symHeaderSize = 30

// SymbolEntry is one ADS symbol from an upload blob.
type SymbolEntry struct {
	EntryLength uint32
	IGroup      uint32
	IOffset     uint32
	Size        uint32
	DataType    uint32
	Flags       uint32
	Name        string
	Type        string
	Comment     string
	// Attributes carries the symbol's PLC attributes
	// (SymFlagAttributes section); empty when absent.
	Attributes []DataTypeAttribute
}

// ParseSymbolEntries walks a symbol upload blob.
// entryLength chains them; strings are NUL-terminated.
func ParseSymbolEntries(blob []byte) ([]SymbolEntry, error) {
	var entries []SymbolEntry
	rest := blob
	for len(rest) > 0 {
		e, n, err := parseSymbolEntry(rest)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
		rest = rest[n:]
	}
	return entries, nil
}

// parseSymbolEntry parses one entry from b.
func parseSymbolEntry(b []byte) (SymbolEntry, int, error) {
	var e SymbolEntry
	if len(b) < symHeaderSize {
		return e, 0, fmt.Errorf("ads: symbol entry too short: %d < %d", len(b), symHeaderSize)
	}
	e.EntryLength = binary.LittleEndian.Uint32(b[0:4])
	e.IGroup = binary.LittleEndian.Uint32(b[4:8])
	e.IOffset = binary.LittleEndian.Uint32(b[8:12])
	e.Size = binary.LittleEndian.Uint32(b[12:16])
	e.DataType = binary.LittleEndian.Uint32(b[16:20])
	e.Flags = binary.LittleEndian.Uint32(b[20:24])
	nameLen := binary.LittleEndian.Uint16(b[24:26])
	typeLen := binary.LittleEndian.Uint16(b[26:28])
	commentLen := binary.LittleEndian.Uint16(b[28:30])

	if e.EntryLength < symHeaderSize || int(e.EntryLength) > len(b) {
		return e, 0, fmt.Errorf("ads: corrupt symbol entry length %d", e.EntryLength)
	}

	body := b[symHeaderSize:e.EntryLength]
	var err error
	e.Name, body, err = parseNulString(body, int(nameLen))
	if err != nil {
		return e, 0, err
	}
	e.Type, body, err = parseNulString(body, int(typeLen))
	if err != nil {
		return e, 0, err
	}
	e.Comment, body, err = parseNulString(body, int(commentLen))
	if err != nil {
		return e, 0, err
	}
	// Optional trailing sections in C# order. The type
	// GUID and extended flags are not modelled; they are
	// skipped so the attribute section stays findable.
	if e.Flags&SymFlagTypeGuid != 0 {
		if len(body) < 16 {
			return e, 0, errors.New("ads: symbol type GUID truncated")
		}
		body = body[16:]
	}
	if e.Flags&SymFlagAttributes != 0 {
		pos, attrs, err := parseDTAttributes(body, 0)
		if err != nil {
			return e, 0, err
		}
		e.Attributes = attrs
		body = body[pos:]
	}
	if e.Flags&SymFlagExtendedFlags != 0 {
		if len(body) < 4 {
			return e, 0, errors.New("ads: symbol extended flags truncated")
		}
		// The u32 value is not modelled.
	}
	// Anything left (refactor chain, padding) is ignored.
	return e, int(e.EntryLength), nil
}

// SymbolEntrySize returns the encoded length of e: the
// 30-byte header, three NUL-terminated strings, and the
// attribute section when attributes are present.
func SymbolEntrySize(e SymbolEntry) int {
	n := symHeaderSize + len(e.Name) + 1 + len(e.Type) + 1 + len(e.Comment) + 1
	if len(e.Attributes) > 0 {
		n += 2 // attribute count
		for _, a := range e.Attributes {
			n += 2 + len(a.Name) + 1 + len(a.Value) + 1
		}
	}
	return n
}

// AppendSymbolEntry appends e's encoded form to dst,
// writing strings in place without scratch allocation.
func AppendSymbolEntry(dst []byte, e SymbolEntry) []byte {
	n := SymbolEntrySize(e)
	start := len(dst)
	if start+n > cap(dst) {
		grown := make([]byte, start, start+n*2)
		copy(grown, dst)
		dst = grown
	}
	dst = dst[:start+n]
	b := dst[start:]
	flags := e.Flags
	if len(e.Attributes) > 0 {
		flags |= SymFlagAttributes
	}
	binary.LittleEndian.PutUint32(b[0:4], uint32(n)) // EntryLength
	binary.LittleEndian.PutUint32(b[4:8], e.IGroup)
	binary.LittleEndian.PutUint32(b[8:12], e.IOffset)
	binary.LittleEndian.PutUint32(b[12:16], e.Size)
	binary.LittleEndian.PutUint32(b[16:20], e.DataType)
	binary.LittleEndian.PutUint32(b[20:24], flags)
	binary.LittleEndian.PutUint16(b[24:26], uint16(len(e.Name)))
	binary.LittleEndian.PutUint16(b[26:28], uint16(len(e.Type)))
	binary.LittleEndian.PutUint16(b[28:30], uint16(len(e.Comment)))
	off := symHeaderSize
	off += copy(b[off:], e.Name)
	b[off] = 0 // terminating NUL
	off++
	off += copy(b[off:], e.Type)
	b[off] = 0
	off++
	off += copy(b[off:], e.Comment)
	b[off] = 0
	off++
	appendSymAttributes(b[off:], e.Attributes)
	return dst
}

// appendSymAttributes writes the attribute section into
// the space SymbolEntrySize reserved: a u16 count, then
// per attribute two u8 lengths (name, value) followed by
// the name and value NUL strings.
func appendSymAttributes(dst []byte, attrs []DataTypeAttribute) {
	if len(attrs) == 0 {
		return
	}
	binary.LittleEndian.PutUint16(dst[0:2], uint16(len(attrs)))
	dst = dst[2:]
	for _, a := range attrs {
		dst[0] = byte(len(a.Name))
		dst[1] = byte(len(a.Value))
		dst = dst[2:]
		dst = dst[copy(dst, a.Name):]
		dst[0] = 0 // terminating NUL
		dst = dst[1:]
		dst = dst[copy(dst, a.Value):]
		dst[0] = 0
		dst = dst[1:]
	}
}

// EncodeSymbolEntry serializes one symbol entry.
// Inverse of parseSymbolEntry.
func EncodeSymbolEntry(e SymbolEntry) []byte {
	return AppendSymbolEntry(make([]byte, 0, SymbolEntrySize(e)), e)
}

// EncodeSymbolEntries concatenates encoded entries.
// This is the symbol upload/download blob format.
func EncodeSymbolEntries(entries []SymbolEntry) []byte {
	total := 0
	for _, e := range entries {
		total += SymbolEntrySize(e)
	}
	blob := make([]byte, 0, total)
	for _, e := range entries {
		blob = AppendSymbolEntry(blob, e)
	}
	return blob
}
