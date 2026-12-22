package ads

import "fmt"

// Typed array support (phase 3, user priority 2026-12-23). Real TwinCAT
// reports ARRAY symbols as BIGTYPE (0x41) — the wire image is a contiguous
// little-endian concatenation of the fixed-size elements — and AdsLib
// accesses individual elements through flattened names (MAIN.byByte[4],
// third_party/ADS/example/example.cpp). EncodeArrayValue and
// DecodeArrayValue are the typed whole-array codecs: they map a Go slice of
// element values to and from that contiguous image, so ARRAY OF
// <fixed-size type> symbols can be handled as []any instead of raw bytes.
//
// Only fixed-size element types are supported: STRING/WSTRING/BIGTYPE are
// variable-size on the wire (their buffer size is per-symbol metadata that
// the value alone does not carry), so arrays of those types are future
// work. Element access one at a time stays available through flattened
// name[i] symbols with the ordinary typed Read/Write.

// ArrayElemSize reports the wire size of one element of an array of
// dataType. It returns false for VOID, STRING, WSTRING, BIGTYPE (no fixed
// size) and for unknown data types.
func ArrayElemSize(dataType uint32) (int, bool) {
	switch dataType {
	case DTBool, DTSInt, DTByte:
		return 1, true
	case DTInt, DTWord:
		return 2, true
	case DTDInt, DTDWord, DTReal:
		return 4, true
	case DTLInt, DTLWord, DTLReal:
		return 8, true
	default:
		return 0, false
	}
}

// EncodeArrayValue encodes values as a contiguous PLC array image: one
// fixed-size element per value, little-endian, in declaration order — the
// wire image a real TwinCAT runtime exposes for an ARRAY OF <fixed-size
// type> symbol (reported as BIGTYPE). Each value must be the native Go
// type its element data type maps to (see EncodeValue); variable-size
// element types (STRING/WSTRING/BIGTYPE), VOID and unknown types are
// rejected. An empty values slice encodes to an empty image.
func EncodeArrayValue(dataType uint32, values []any) ([]byte, error) {
	elemSize, ok := ArrayElemSize(dataType)
	if !ok {
		return nil, fmt.Errorf("ads: array encode: data type 0x%X has no fixed element size", dataType)
	}
	out := make([]byte, 0, elemSize*len(values))
	for i, v := range values {
		b, err := EncodeValue(dataType, v)
		if err != nil {
			return nil, fmt.Errorf("ads: array encode: element %d: %w", i, err)
		}
		if len(b) != elemSize {
			return nil, fmt.Errorf("ads: array encode: element %d encoded to %d bytes, want %d",
				i, len(b), elemSize)
		}
		out = append(out, b...)
	}
	return out, nil
}

// DecodeArrayValue decodes a contiguous PLC array image into its element
// values — the exact inverse of EncodeArrayValue. data must be a whole
// number of fixed-size elements; the element count is len(data)/elemSize.
// Each element decodes to the native Go type its data type maps to (see
// DecodeValue); an empty image decodes to an empty slice.
func DecodeArrayValue(dataType uint32, data []byte) ([]any, error) {
	elemSize, ok := ArrayElemSize(dataType)
	if !ok {
		return nil, fmt.Errorf("ads: array decode: data type 0x%X has no fixed element size", dataType)
	}
	if len(data)%elemSize != 0 {
		return nil, fmt.Errorf("ads: array decode: %d bytes is not a multiple of the %d-byte element size",
			len(data), elemSize)
	}
	count := len(data) / elemSize
	out := make([]any, count)
	for i := 0; i < count; i++ {
		v, err := DecodeValue(dataType, data[i*elemSize:(i+1)*elemSize])
		if err != nil {
			return nil, fmt.Errorf("ads: array decode: element %d: %w", i, err)
		}
		out[i] = v
	}
	return out, nil
}
