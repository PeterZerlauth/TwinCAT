package client

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Typed array support: a PLC array is one BIGTYPE
// symbol holding a contiguous image of its elements.

// ReadArray reads an array symbol and decodes it
// element by element into an []any.
func (c *Client) ReadArray(name string, elemDT uint32) ([]any, error) {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return nil, err
	}
	// PLCs report arrays with element type (e.g., DINT) not BIGTYPE.
	// Check Type string for "ARRAY" to confirm it's an array.
	if entry.DataType != symbol.BIGTYPE && !isArrayType(entry.Type) {
		return nil, fmt.Errorf("client.ReadArray: %s is %s (0x%X), not an array",
			name, symbol.DataTypeName(entry.DataType), entry.DataType)
	}
	// The upload's IOffset is not always a handle (TC3
	// reports addresses); resolve the real one via 0xF003.
	handle, err := c.CreateHandle(name)
	if err != nil {
		return nil, err
	}
	data, err := c.ReadByHandle(handle, entry.Size)
	if err != nil {
		return nil, err
	}
	return symbol.DecodeArrayValue(elemDT, data)
}

// isArrayType checks if a Type string indicates an array.
func isArrayType(typeStr string) bool {
	return len(typeStr) >= 5 && typeStr[:5] == "ARRAY"
}

// WriteArray encodes values as an array image and
// writes it by handle; elemDT is the element type.
func (c *Client) WriteArray(name string, elemDT uint32, values []any) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	// PLCs report arrays with element type (e.g., DINT) not BIGTYPE.
	// Check Type string for "ARRAY" to confirm it's an array.
	if entry.DataType != symbol.BIGTYPE && !isArrayType(entry.Type) {
		return fmt.Errorf("client.WriteArray: %s is %s (0x%X), not an array",
			name, symbol.DataTypeName(entry.DataType), entry.DataType)
	}
	data, err := symbol.EncodeArrayValue(elemDT, values)
	if err != nil {
		return err
	}
	if len(data) != int(entry.Size) {
		return fmt.Errorf("client.WriteArray: %s is a %d-byte array, got %d bytes of elements",
			name, entry.Size, len(data))
	}
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}
