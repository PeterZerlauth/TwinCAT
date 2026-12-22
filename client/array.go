package client

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Typed array support (phase 3, user priority 2026-12-23): the Go
// counterpart of AdsLib's AdsVariable<std::array<T, N>> whole-array access
// (third_party/ADS/example/example.cpp). A fixed-size PLC array is one
// BIGTYPE symbol whose value is a contiguous little-endian image of its
// fixed-size elements; ReadArray and WriteArray map that image to and from
// a Go slice of element values (ads.EncodeArrayValue /
// ads.DecodeArrayValue).
//
// elemDT is the array's element data type (DTDInt, DTReal, …). The wire
// carries no element-type metadata — real TwinCAT reports every array as
// BIGTYPE — so the caller declares the layout, exactly like the C++ caller
// declares std::array<T, N>. Single-element access stays available through
// flattened name[i] symbols with the ordinary typed Read/Write.

// ReadArray reads a fixed-size array symbol and decodes it element by
// element: the symbol's whole BIGTYPE image comes back as []any, one native
// Go value per element (see ads.DecodeArrayValue for the element types).
// It is the typed counterpart of reading a whole C++ std::array variable.
func (c *Client) ReadArray(name string, elemDT uint32) ([]any, error) {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return nil, err
	}
	if entry.DataType != ads.DTBigType {
		return nil, fmt.Errorf("client.ReadArray: %s is %s (0x%X), not a BIGTYPE array",
			name, ads.DataTypeName(entry.DataType), entry.DataType)
	}
	data, err := c.ReadByHandle(entry.IOffset, entry.Size)
	if err != nil {
		return nil, err
	}
	return ads.DecodeArrayValue(elemDT, data)
}

// WriteArray encodes values as a contiguous array image (one fixed-size
// element per value, ads.EncodeArrayValue) and writes the whole image by
// handle. The image length must match the symbol's declared size exactly —
// the BIGTYPE exact-size write rule — and a mismatch fails client-side
// before any wire traffic. elemDT is the array's element data type (see
// ReadArray).
func (c *Client) WriteArray(name string, elemDT uint32, values []any) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	if entry.DataType != ads.DTBigType {
		return fmt.Errorf("client.WriteArray: %s is %s (0x%X), not a BIGTYPE array",
			name, ads.DataTypeName(entry.DataType), entry.DataType)
	}
	data, err := ads.EncodeArrayValue(elemDT, values)
	if err != nil {
		return err
	}
	if len(data) != int(entry.Size) {
		return fmt.Errorf("client.WriteArray: %s is a %d-byte array, got %d bytes of elements",
			name, entry.Size, len(data))
	}
	return c.WriteByHandle(entry.IOffset, data)
}
