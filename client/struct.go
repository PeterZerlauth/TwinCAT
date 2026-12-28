package client

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Typed struct support: a PLC STRUCT is one BIGTYPE
// symbol holding its fields' memory image. TC3 aligns
// members naturally by default; pack_mode '1' packs.

// structLayoutFor matches the field spec against the
// symbol's size: TC3 default alignment first, then packed.
func structLayoutFor(op, name string, size uint32, fields []ads.StructField) (ads.StructLayout, error) {
	packed, err := ads.StructImageSize(ads.LayoutPacked, fields)
	if err != nil {
		return 0, err
	}
	aligned, err := ads.StructImageSize(ads.LayoutAligned, fields)
	if err != nil {
		return 0, err
	}
	// Equal sizes mean identical images: no padding fits.
	if uint32(aligned) == size {
		return ads.LayoutAligned, nil
	}
	if uint32(packed) == size {
		return ads.LayoutPacked, nil
	}
	return 0, fmt.Errorf("client.%s: %s is a %d-byte struct; the fields give %d bytes packed or %d bytes aligned",
		op, name, size, packed, aligned)
}

// ReadStruct reads a struct symbol and decodes it
// field by field, positionally matching fields.
// The TC3 layout is detected from the symbol's size.
func (c *Client) ReadStruct(name string, fields ...ads.StructField) ([]any, error) {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return nil, err
	}
	if entry.DataType != ads.DTBigType {
		return nil, fmt.Errorf("client.ReadStruct: %s is %s (0x%X), not a BIGTYPE struct",
			name, ads.DataTypeName(entry.DataType), entry.DataType)
	}
	layout, err := structLayoutFor("ReadStruct", name, entry.Size, fields)
	if err != nil {
		return nil, err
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
	return ads.DecodeStructValue(layout, fields, data)
}

// WriteStruct encodes the fields' values and writes
// the image by handle; the layout is size-detected.
func (c *Client) WriteStruct(name string, fields ...ads.StructField) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	if entry.DataType != ads.DTBigType {
		return fmt.Errorf("client.WriteStruct: %s is %s (0x%X), not a BIGTYPE struct",
			name, ads.DataTypeName(entry.DataType), entry.DataType)
	}
	layout, err := structLayoutFor("WriteStruct", name, entry.Size, fields)
	if err != nil {
		return err
	}
	data, err := ads.EncodeStructValue(layout, fields, ads.FieldValues(fields))
	if err != nil {
		return err
	}
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}
