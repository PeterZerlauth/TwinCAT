package client

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Typed struct support: a PLC STRUCT is one BIGTYPE
// symbol holding the packed image of its fields.

// ReadStruct reads a struct symbol and decodes it
// field by field, positionally matching fields.
func (c *Client) ReadStruct(name string, fields ...ads.StructField) ([]any, error) {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return nil, err
	}
	if entry.DataType != ads.DTBigType {
		return nil, fmt.Errorf("client.ReadStruct: %s is %s (0x%X), not a BIGTYPE struct",
			name, ads.DataTypeName(entry.DataType), entry.DataType)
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
	return ads.DecodeStructValue(fields, data)
}

// WriteStruct encodes the fields' values as a packed
// image and writes it by handle.
func (c *Client) WriteStruct(name string, fields ...ads.StructField) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	if entry.DataType != ads.DTBigType {
		return fmt.Errorf("client.WriteStruct: %s is %s (0x%X), not a BIGTYPE struct",
			name, ads.DataTypeName(entry.DataType), entry.DataType)
	}
	data, err := ads.EncodeStructValue(fields, ads.FieldValues(fields))
	if err != nil {
		return err
	}
	if len(data) != int(entry.Size) {
		return fmt.Errorf("client.WriteStruct: %s is a %d-byte struct, got %d bytes of fields",
			name, entry.Size, len(data))
	}
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}
