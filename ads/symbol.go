package ads

import (
	"encoding/binary"
	"fmt"
)

// Symbol data type codes (ADSDATATYPEID table).
// BOOL is 0x21 (ADST_BIT); there is no code 0x01.
const (
	DTVoid    uint32 = 0x00
	DTInt     uint32 = 0x02 // INT16
	DTDInt    uint32 = 0x03 // INT32
	DTReal    uint32 = 0x04 // REAL32
	DTLReal   uint32 = 0x05 // REAL64
	DTSInt    uint32 = 0x10 // SINT (INT8)
	DTByte    uint32 = 0x11 // BYTE (UINT8)
	DTWord    uint32 = 0x12 // WORD (UINT16)
	DTDWord   uint32 = 0x13 // DWORD (UINT32)
	DTLInt    uint32 = 0x14 // LINT (INT64)
	DTLWord   uint32 = 0x15 // LWORD (UINT64)
	DTString  uint32 = 0x1E // STRING
	DTWString uint32 = 0x1F // WSTRING
	DTBool    uint32 = 0x21 // BOOL (ADST_BIT)
	DTBigType uint32 = 0x41 // struct / array / user-defined type
)

// DataTypeName renders a type code as its PLC name.
// Unknown codes render as "0x%02X".
func DataTypeName(dt uint32) string {
	switch dt {
	case DTVoid:
		return "VOID"
	case DTInt:
		return "INT"
	case DTDInt:
		return "DINT"
	case DTReal:
		return "REAL"
	case DTLReal:
		return "LREAL"
	case DTSInt:
		return "SINT"
	case DTByte:
		return "BYTE"
	case DTWord:
		return "WORD"
	case DTDWord:
		return "DWORD"
	case DTLInt:
		return "LINT"
	case DTLWord:
		return "LWORD"
	case DTString:
		return "STRING"
	case DTWString:
		return "WSTRING"
	case DTBool:
		return "BOOL"
	case DTBigType:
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
	e.Comment, _, err = parseNulString(body, int(commentLen))
	if err != nil {
		return e, 0, err
	}
	return e, int(e.EntryLength), nil
}

// SymbolEntrySize returns the encoded length of e: the
// 30-byte header plus three NUL-terminated strings.
func SymbolEntrySize(e SymbolEntry) int {
	return symHeaderSize + len(e.Name) + 1 + len(e.Type) + 1 + len(e.Comment) + 1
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
	binary.LittleEndian.PutUint32(b[0:4], uint32(n)) // EntryLength
	binary.LittleEndian.PutUint32(b[4:8], e.IGroup)
	binary.LittleEndian.PutUint32(b[8:12], e.IOffset)
	binary.LittleEndian.PutUint32(b[12:16], e.Size)
	binary.LittleEndian.PutUint32(b[16:20], e.DataType)
	binary.LittleEndian.PutUint32(b[20:24], e.Flags)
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
	return dst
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
