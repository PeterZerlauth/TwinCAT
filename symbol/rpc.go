package symbol

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// RPC parameters use symbol-value data-type codes;
// variable-size types need an explicit buffer size.

// AppendU32 appends v to dst as a little-endian
// uint32 and returns the extended buffer.
func AppendU32(dst []byte, v uint32) []byte {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	return append(dst, tmp[:]...)
}

// RpcEncodeParam encodes one RPC parameter value.
// STRING/WSTRING need size; BIGTYPE takes raw bytes.
func RpcEncodeParam(dataType uint32, size int, v any) ([]byte, error) {
	switch dataType {
	case VOID:
		return nil, errors.New("ads: rpc encode: VOID has no encoding")
	case STRING:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("ads: rpc encode STRING: got %T, want string", v)
		}
		return EncodePlcString(s, size)
	case WSTRING:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("ads: rpc encode WSTRING: got %T, want string", v)
		}
		return EncodePlcWString(s, size)
	case BIGTYPE:
		b, ok := v.([]byte)
		if !ok {
			return nil, fmt.Errorf("ads: rpc encode BIGTYPE: got %T, want []byte", v)
		}
		out := make([]byte, len(b))
		copy(out, b)
		return out, nil
	default:
		return EncodeValue(dataType, v)
	}
}

// RpcDecodeParam decodes one RPC parameter value;
// the exact inverse of RpcEncodeParam.
func RpcDecodeParam(dataType uint32, b []byte) (any, error) {
	switch dataType {
	case VOID:
		return nil, errors.New("ads: rpc decode: VOID has no encoding")
	case STRING:
		return DecodePlcString(b)
	case WSTRING:
		return DecodePlcWString(b)
	case BIGTYPE:
		out := make([]byte, len(b))
		copy(out, b)
		return out, nil
	default:
		return DecodeValue(dataType, b)
	}
}
