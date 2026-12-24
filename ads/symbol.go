package ads

import (
	"encoding/binary"
	"fmt"
	"math"
)

// Symbol data type codes, per the official ADSDATATYPEID table (TwinCAT 2
// ADS manual §4.7.1, TwinCAT 3 Tc2_Utilities, TwinCAT.Ads AdsDatatypeId —
// all identical). Note: BOOL is ADST_BIT = 0x21; there is no type code 0x01.
// STRING/WSTRING buffers are NUL-terminated and fixed-size (see
// plcstring.go): DecodeValue handles them, EncodeValue cannot (the buffer
// size is not derivable from the value — use EncodePlcString/EncodePlcWString
// with the symbol's wire size). BIGTYPE (struct/array/user-defined) carries
// its value as the raw little-endian memory image — EncodeValue/DecodeValue
// pass []byte through. VOID has no encoding.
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

// DataTypeName renders a data type code as its TwinCAT type name (the PLC
// type column of the ADSDATATYPEID table). Unknown codes render as
// "0x%02X" with the hex value.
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

// symHeaderSize is the size of the AdsSymbolEntry header: 6 x u32 + 3 x u16.
const symHeaderSize = 30

// SymbolEntry describes one ADS symbol, as returned in the symbol upload
// blob (IGrpSymUpload) or via IGrpSymInfoByNameEx.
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

// ParseSymbolEntries walks a symbol upload blob and returns every entry.
//
// Each entry is a 30-byte header followed by three NUL-terminated strings
// (name, type, comment); the declared lengths do NOT count the NUL, the
// wire bytes do. entryLength chains entries together.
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

// parseSymbolEntry parses one entry from b and returns the number of bytes
// consumed.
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

	// Strings live inside the entry, each as length bytes plus a NUL
	// (parseNulString in nulstring.go).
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

// EncodeSymbolEntry serializes one symbol entry: the 30-byte header
// followed by the three NUL-terminated strings (name, type, comment). The
// declared string lengths do not count the NUL; EntryLength is computed
// here and chains the entry — the exact inverse of parseSymbolEntry.
func EncodeSymbolEntry(e SymbolEntry) []byte {
	name, typ, comment := []byte(e.Name), []byte(e.Type), []byte(e.Comment)
	body := len(name) + 1 + len(typ) + 1 + len(comment) + 1
	b := make([]byte, symHeaderSize+body)
	binary.LittleEndian.PutUint32(b[0:4], uint32(symHeaderSize+body)) // EntryLength
	binary.LittleEndian.PutUint32(b[4:8], e.IGroup)
	binary.LittleEndian.PutUint32(b[8:12], e.IOffset)
	binary.LittleEndian.PutUint32(b[12:16], e.Size)
	binary.LittleEndian.PutUint32(b[16:20], e.DataType)
	binary.LittleEndian.PutUint32(b[20:24], e.Flags)
	binary.LittleEndian.PutUint16(b[24:26], uint16(len(name)))
	binary.LittleEndian.PutUint16(b[26:28], uint16(len(typ)))
	binary.LittleEndian.PutUint16(b[28:30], uint16(len(comment)))
	off := symHeaderSize
	for _, s := range [][]byte{name, typ, comment} {
		off += copy(b[off:], s)
		b[off] = 0 // terminating NUL
		off++
	}
	return b
}

// EncodeSymbolEntries serializes entries into a blob — the concatenation of
// the encoded entries, the form the symbol upload (0xF00B) and download
// (0xF00A) index groups carry. ParseSymbolEntries is its inverse.
func EncodeSymbolEntries(entries []SymbolEntry) []byte {
	var blob []byte
	for _, e := range entries {
		blob = append(blob, EncodeSymbolEntry(e)...)
	}
	return blob
}

// EncodeValue encodes v according to the ADS data type code.
//
// Each integer ADS type accepts its native Go type (int16, uint32, …) and a
// plain Go int, range-checked against the wire width, so callers holding
// ordinary int values need no manual casts. DecodeValue always returns the
// native wire type, so encode→decode round trips stay type-stable.
func EncodeValue(dataType uint32, v any) ([]byte, error) {
	switch dataType {
	case DTBool:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("ads: encode bool: got %T", v)
		}
		out := make([]byte, 1)
		if b {
			out[0] = 1
		}
		return out, nil
	case DTInt:
		var i int16
		switch n := v.(type) {
		case int16:
			i = n
		case int:
			if n < math.MinInt16 || n > math.MaxInt16 {
				return nil, fmt.Errorf("ads: encode int: %d out of int16 range", n)
			}
			i = int16(n)
		default:
			return nil, fmt.Errorf("ads: encode int: got %T", v)
		}
		out := make([]byte, 2)
		binary.LittleEndian.PutUint16(out, uint16(i))
		return out, nil
	case DTDInt:
		var i int32
		switch n := v.(type) {
		case int32:
			i = n
		case int:
			if n < math.MinInt32 || n > math.MaxInt32 {
				return nil, fmt.Errorf("ads: encode dint: %d out of int32 range", n)
			}
			i = int32(n)
		default:
			return nil, fmt.Errorf("ads: encode dint: got %T", v)
		}
		out := make([]byte, 4)
		binary.LittleEndian.PutUint32(out, uint32(i))
		return out, nil
	case DTSInt:
		var i int8
		switch n := v.(type) {
		case int8:
			i = n
		case int:
			if n < math.MinInt8 || n > math.MaxInt8 {
				return nil, fmt.Errorf("ads: encode sint: %d out of int8 range", n)
			}
			i = int8(n)
		default:
			return nil, fmt.Errorf("ads: encode sint: got %T", v)
		}
		return []byte{uint8(i)}, nil
	case DTReal:
		f, ok := v.(float32)
		if !ok {
			return nil, fmt.Errorf("ads: encode real: got %T", v)
		}
		out := make([]byte, 4)
		binary.LittleEndian.PutUint32(out, math.Float32bits(f))
		return out, nil
	case DTLReal:
		f, ok := v.(float64)
		if !ok {
			return nil, fmt.Errorf("ads: encode lreal: got %T", v)
		}
		out := make([]byte, 8)
		binary.LittleEndian.PutUint64(out, math.Float64bits(f))
		return out, nil
	case DTByte:
		var b uint8
		switch n := v.(type) {
		case uint8:
			b = n
		case int:
			if n < 0 || n > math.MaxUint8 {
				return nil, fmt.Errorf("ads: encode byte: %d out of uint8 range", n)
			}
			b = uint8(n)
		default:
			return nil, fmt.Errorf("ads: encode byte: got %T", v)
		}
		return []byte{b}, nil
	case DTWord:
		var w uint16
		switch n := v.(type) {
		case uint16:
			w = n
		case int:
			if n < 0 || n > math.MaxUint16 {
				return nil, fmt.Errorf("ads: encode word: %d out of uint16 range", n)
			}
			w = uint16(n)
		default:
			return nil, fmt.Errorf("ads: encode word: got %T", v)
		}
		out := make([]byte, 2)
		binary.LittleEndian.PutUint16(out, w)
		return out, nil
	case DTDWord:
		var d uint32
		switch n := v.(type) {
		case uint32:
			d = n
		case int:
			if n < 0 || uint64(n) > math.MaxUint32 {
				return nil, fmt.Errorf("ads: encode dword: %d out of uint32 range", n)
			}
			d = uint32(n)
		default:
			return nil, fmt.Errorf("ads: encode dword: got %T", v)
		}
		out := make([]byte, 4)
		binary.LittleEndian.PutUint32(out, d)
		return out, nil
	case DTLInt:
		var l int64
		switch n := v.(type) {
		case int64:
			l = n
		case int:
			// int is at most 64 bits wide on every platform Go
			// supports, so it always fits into int64 — no range
			// check needed (staticcheck SA4003).
			l = int64(n)
		default:
			return nil, fmt.Errorf("ads: encode lint: got %T", v)
		}
		out := make([]byte, 8)
		binary.LittleEndian.PutUint64(out, uint64(l))
		return out, nil
	case DTLWord:
		var l uint64
		switch n := v.(type) {
		case uint64:
			l = n
		case int:
			if n < 0 {
				return nil, fmt.Errorf("ads: encode lword: %d is negative", n)
			}
			l = uint64(n)
		default:
			return nil, fmt.Errorf("ads: encode lword: got %T", v)
		}
		out := make([]byte, 8)
		binary.LittleEndian.PutUint64(out, l)
		return out, nil
	case DTBigType:
		// A struct/array/user-defined value IS its raw little-endian
		// memory image: the bytes are the value (unlike the PLC strings
		// below, whose buffer size the value cannot carry).
		b, ok := v.([]byte)
		if !ok {
			return nil, fmt.Errorf("ads: encode bigtype: got %T, want []byte", v)
		}
		return append(make([]byte, 0, len(b)), b...), nil
	case DTString, DTWString:
		// A PLC string buffer's size is the symbol's declared wire size,
		// not derivable from the value alone — the caller must supply it.
		return nil, fmt.Errorf("ads: encode %s: buffer size unknown; use ads.EncodePlcString/EncodePlcWString with the symbol's wire size", DataTypeName(dataType))
	default:
		return nil, fmt.Errorf("ads: unsupported data type 0x%X", dataType)
	}
}

// DecodeValue decodes b according to the ADS data type code.
func DecodeValue(dataType uint32, b []byte) (any, error) {
	switch dataType {
	case DTBool:
		if len(b) < 1 {
			return nil, fmt.Errorf("ads: decode bool: need 1 byte, got %d", len(b))
		}
		return b[0] != 0, nil
	case DTInt:
		if len(b) < 2 {
			return nil, fmt.Errorf("ads: decode int: need 2 bytes, got %d", len(b))
		}
		return int16(binary.LittleEndian.Uint16(b)), nil
	case DTDInt:
		if len(b) < 4 {
			return nil, fmt.Errorf("ads: decode dint: need 4 bytes, got %d", len(b))
		}
		return int32(binary.LittleEndian.Uint32(b)), nil
	case DTSInt:
		if len(b) < 1 {
			return nil, fmt.Errorf("ads: decode sint: need 1 byte, got %d", len(b))
		}
		return int8(b[0]), nil
	case DTReal:
		if len(b) < 4 {
			return nil, fmt.Errorf("ads: decode real: need 4 bytes, got %d", len(b))
		}
		return math.Float32frombits(binary.LittleEndian.Uint32(b)), nil
	case DTLReal:
		if len(b) < 8 {
			return nil, fmt.Errorf("ads: decode lreal: need 8 bytes, got %d", len(b))
		}
		return math.Float64frombits(binary.LittleEndian.Uint64(b)), nil
	case DTByte:
		if len(b) < 1 {
			return nil, fmt.Errorf("ads: decode byte: need 1 byte, got %d", len(b))
		}
		return b[0], nil
	case DTWord:
		if len(b) < 2 {
			return nil, fmt.Errorf("ads: decode word: need 2 bytes, got %d", len(b))
		}
		return binary.LittleEndian.Uint16(b), nil
	case DTDWord:
		if len(b) < 4 {
			return nil, fmt.Errorf("ads: decode dword: need 4 bytes, got %d", len(b))
		}
		return binary.LittleEndian.Uint32(b), nil
	case DTLInt:
		if len(b) < 8 {
			return nil, fmt.Errorf("ads: decode lint: need 8 bytes, got %d", len(b))
		}
		return int64(binary.LittleEndian.Uint64(b)), nil
	case DTLWord:
		if len(b) < 8 {
			return nil, fmt.Errorf("ads: decode lword: need 8 bytes, got %d", len(b))
		}
		return binary.LittleEndian.Uint64(b), nil
	case DTBigType:
		// The raw memory image is the value; copy it so the caller never
		// aliases the buffer it was decoded from.
		return append(make([]byte, 0, len(b)), b...), nil
	case DTString:
		s, err := DecodePlcString(b)
		if err != nil {
			return nil, err
		}
		return s, nil
	case DTWString:
		s, err := DecodePlcWString(b)
		if err != nil {
			return nil, err
		}
		return s, nil
	default:
		return nil, fmt.Errorf("ads: unsupported data type 0x%X", dataType)
	}
}
