package ads

import (
	"encoding/binary"
	"fmt"
	"math"
)

// EncodeValue encodes v per the ADS data type code.
// Integers also accept plain Go int, range-checked.
func EncodeValue(dataType uint32, v any) ([]byte, error) { //nolint:gocyclo,funlen // one case per ADS type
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
			// Go int is ≤64 bits, so it always fits int64;
			// no range check needed (staticcheck SA4003).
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
		// BIGTYPE: the raw memory image is the value itself.
		b, ok := v.([]byte)
		if !ok {
			return nil, fmt.Errorf("ads: encode bigtype: got %T, want []byte", v)
		}
		return append(make([]byte, 0, len(b)), b...), nil
	case DTString, DTWString:
		return nil, fmt.Errorf("ads: encode %s: buffer size unknown; "+
			"use ads.EncodePlcString/EncodePlcWString with the symbol's wire size",
			DataTypeName(dataType))
	default:
		return nil, fmt.Errorf("ads: unsupported data type 0x%X", dataType)
	}
}

// DecodeValue decodes b per the ADS data type code.
func DecodeValue(dataType uint32, b []byte) (any, error) { //nolint:gocyclo // one case per ADS type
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
		// Copy the image so the caller never aliases b.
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
