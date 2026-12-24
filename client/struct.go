package client

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Typed struct support (phase 3, user priority 2026-12-23): the Go
// counterpart of reading a whole PLC STRUCT. A struct is one BIGTYPE symbol
// whose value is the packed little-endian memory image of its fields;
// ReadStruct and WriteStruct map that image to and from the field values
// (ads.EncodeStructValue / ads.DecodeStructValue), with the field layout
// (ads.StructField) declared by the caller — the wire carries no
// layout metadata, exactly like the array and RPC APIs. Single-member access
// stays available through flattened name.field symbols with the ordinary
// typed Read/Write.

// ReadStruct reads a struct symbol and decodes it field by field: the
// symbol's whole BIGTYPE image comes back as []any, one native Go value per
// field, positionally matching the fields declaration (fields[i].Name is
// values[i]; see ads.DecodeStructValue for the field types). Declare the
// layout with ads.Field / ads.StringField / ads.WStringField (the values they
// carry are ignored on read). It is the typed counterpart of reading a whole
// struct variable.
func (c *Client) ReadStruct(name string, fields ...ads.StructField) ([]any, error) {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return nil, err
	}
	if entry.DataType != ads.DTBigType {
		return nil, fmt.Errorf("client.ReadStruct: %s is %s (0x%X), not a BIGTYPE struct",
			name, ads.DataTypeName(entry.DataType), entry.DataType)
	}
	data, err := c.ReadByHandle(entry.IOffset, entry.Size)
	if err != nil {
		return nil, err
	}
	return ads.DecodeStructValue(fields, data)
}

// WriteStruct encodes the fields' values as a packed struct image
// (ads.EncodeStructValue) and writes the whole image by handle. Declare the
// fields with ads.Field / ads.StringField / ads.WStringField, each carrying
// its value. The image length must match the symbol's declared size exactly —
// the BIGTYPE exact-size write rule — and a mismatch fails client-side before
// any wire traffic.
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
	return c.WriteByHandle(entry.IOffset, data)
}
