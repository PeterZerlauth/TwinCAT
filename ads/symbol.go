package ads

import (
	"encoding/binary"
	"fmt"
	"math"
)

// Symbol data type codes (TwinCAT ADSTYPES).
const (
	DTBool  uint32 = 0x01
	DTInt   uint32 = 0x02
	DTDInt  uint32 = 0x03
	DTReal  uint32 = 0x04
	DTLReal uint32 = 0x05
	DTByte  uint32 = 0x11
	DTWord  uint32 = 0x12
	DTDWord uint32 = 0x13
	DTLWord uint32 = 0x15
)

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

	// Strings live inside the entry, each as length bytes plus a NUL.
	body := b[symHeaderSize:e.EntryLength]
	var err error
	e.Name, body, err = parseSymbolString(body, int(nameLen))
	if err != nil {
		return e, 0, err
	}
	e.Type, body, err = parseSymbolString(body, int(typeLen))
	if err != nil {
		return e, 0, err
	}
	e.Comment, body, err = parseSymbolString(body, int(commentLen))
	if err != nil {
		return e, 0, err
	}
	return e, int(e.EntryLength), nil
}

// parseSymbolString reads one NUL-terminated string from the front of b.
// The declared length must fit together with its NUL byte.
func parseSymbolString(b []byte, length int) (string, []byte, error) {
	if length >= len(b) {
		return "", nil, fmt.Errorf("ads: corrupt symbol string length %d", length)
	}
	s := string(b[:length])
	return s, b[length+1:], nil
}

// EncodeValue encodes v according to the ADS data type code.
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
		i, ok := v.(int16)
		if !ok {
			return nil, fmt.Errorf("ads: encode int: got %T", v)
		}
		out := make([]byte, 2)
		binary.LittleEndian.PutUint16(out, uint16(i))
		return out, nil
	case DTDInt:
		i, ok := v.(int32)
		if !ok {
			return nil, fmt.Errorf("ads: encode dint: got %T", v)
		}
		out := make([]byte, 4)
		binary.LittleEndian.PutUint32(out, uint32(i))
		return out, nil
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
		i, ok := v.(uint8)
		if !ok {
			return nil, fmt.Errorf("ads: encode byte: got %T", v)
		}
		return []byte{i}, nil
	case DTWord:
		i, ok := v.(uint16)
		if !ok {
			return nil, fmt.Errorf("ads: encode word: got %T", v)
		}
		out := make([]byte, 2)
		binary.LittleEndian.PutUint16(out, i)
		return out, nil
	case DTDWord:
		i, ok := v.(uint32)
		if !ok {
			return nil, fmt.Errorf("ads: encode dword: got %T", v)
		}
		out := make([]byte, 4)
		binary.LittleEndian.PutUint32(out, i)
		return out, nil
	case DTLWord:
		i, ok := v.(uint64)
		if !ok {
			return nil, fmt.Errorf("ads: encode lword: got %T", v)
		}
		out := make([]byte, 8)
		binary.LittleEndian.PutUint64(out, i)
		return out, nil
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
	case DTLWord:
		if len(b) < 8 {
			return nil, fmt.Errorf("ads: decode lword: need 8 bytes, got %d", len(b))
		}
		return binary.LittleEndian.Uint64(b), nil
	default:
		return nil, fmt.Errorf("ads: unsupported data type 0x%X", dataType)
	}
}
