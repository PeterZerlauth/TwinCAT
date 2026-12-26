package client

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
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

// WriteArray encodes values as an array image and
// writes it by handle; elemDT is the element type.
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
