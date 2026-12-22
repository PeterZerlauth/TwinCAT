package ads

import "fmt"

// RPC method parameters ride the same data-type codes as symbol values
// (ADSDATATYPEID), so their wire encoding is the symbol-value encoding with
// one addition: variable-size types (STRING/WSTRING/BIGTYPE) need the
// buffer size, which the value alone does not carry (see EncodeValue's
// STRING rejection). RpcEncodeParam/RpcDecodeParam are the single source of
// truth for that encoding, shared by the server (which declares the
// parameters) and the client (which encodes the arguments and decodes the
// return value and OUT parameters).
//
// size is the parameter's wire size: for STRING/WSTRING it is the whole
// NUL-terminated buffer (the PLC buffer for STRING(size-1) /
// WSTRING(size/2-1)); for BIGTYPE it is only informational (the value is
// the image); for fixed-size types it is ignored. DTVoid has no encoding —
// it is only meaningful as a method's "no return value" marker.

// RpcEncodeParam encodes one RPC parameter value per its declaration:
// STRING/WSTRING take a Go string and produce exactly size bytes (the PLC
// buffer, text too long for the buffer is an error); BIGTYPE takes the raw
// []byte memory image — for a typed array parameter, encode it with
// EncodeArrayValue first and pass the image; every fixed-size type takes
// the native Go value its data type maps to (see EncodeValue). The returned
// bytes are the exact wire image of the value.
func RpcEncodeParam(dataType uint32, size int, v any) ([]byte, error) {
	switch dataType {
	case DTVoid:
		return nil, fmt.Errorf("ads: rpc encode: VOID has no encoding")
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

// RpcDecodeParam decodes one RPC parameter value per its declaration — the
// exact inverse of RpcEncodeParam: STRING/WSTRING buffers become Go strings
// (text up to the first NUL), BIGTYPE becomes a fresh []byte copy of the
// memory image, fixed-size types become their native Go value (see
// DecodeValue). The buffers are self-delimiting; no size is needed.
func RpcDecodeParam(dataType uint32, b []byte) (any, error) {
	switch dataType {
	case DTVoid:
		return nil, fmt.Errorf("ads: rpc decode: VOID has no encoding")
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
