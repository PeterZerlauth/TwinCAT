package ads

import (
	"errors"
	"fmt"
)

// RPC parameters use symbol-value data-type codes;
// variable-size types need an explicit buffer size.

// RpcEncodeParam encodes one RPC parameter value.
// STRING/WSTRING need size; BIGTYPE takes raw bytes.
func RpcEncodeParam(dataType uint32, size int, v any) ([]byte, error) {
	switch dataType {
	case DTVoid:
		return nil, errors.New("ads: rpc encode: VOID has no encoding")
	case DTString:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("ads: rpc encode STRING: got %T, want string", v)
		}
		return EncodePlcString(s, size)
	case DTWString:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("ads: rpc encode WSTRING: got %T, want string", v)
		}
		return EncodePlcWString(s, size)
	case DTBigType:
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
	case DTVoid:
		return nil, errors.New("ads: rpc decode: VOID has no encoding")
	case DTString:
		return DecodePlcString(b)
	case DTWString:
		return DecodePlcWString(b)
	case DTBigType:
		out := make([]byte, len(b))
		copy(out, b)
		return out, nil
	default:
		return DecodeValue(dataType, b)
	}
}
