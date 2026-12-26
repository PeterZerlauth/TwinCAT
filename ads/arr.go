package ads

import "fmt"

// Typed arrays: ARRAY symbols are BIGTYPE on the wire,
// a contiguous image of fixed-size elements.

// ArrayElemSize reports an element's fixed wire size.
// ok is false for variable-size or unknown types.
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

// EncodeArrayValue encodes []any as a PLC array image.
// Inverse: DecodeArrayValue. Fixed-size types only.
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

// DecodeArrayValue decodes a PLC array image.
// Inverse of EncodeArrayValue; fixed-size types only.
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
