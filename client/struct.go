package client

import (
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// Typed struct support: a PLC STRUCT is one BIGTYPE
// symbol holding its fields' memory image. TC3's default
// pack mode aligns members; pack_mode '0'/'1' packs them.
// Fields may nest: see symbol.NestedStructField.

// SetPackMode sets the layout ReadStruct and WriteStruct
// use; the default is LayoutAligned, the TC3 default DUT
// layout. Packed fits DUTs declaring a pack_mode.
func (c *Client) SetPackMode(layout symbol.StructLayout) {
	c.stateMu.Lock()
	c.packMode = layout
	c.stateMu.Unlock()
}

// structPackMode returns the client's current pack mode.
func (c *Client) structPackMode() symbol.StructLayout {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.packMode
}

// checkStructSize validates the pack-mode image size
// against the symbol's size; layouts are never guessed.
func checkStructSize(op, name string, size uint32, fields []symbol.StructField, layout symbol.StructLayout) error {
	n, err := symbol.StructImageSize(layout, fields)
	if err != nil {
		return err
	}
	if uint32(n) == size {
		return nil
	}
	// Diagnostic only: report the other layout's size.
	other := symbol.LayoutPacked
	if layout == symbol.LayoutPacked {
		other = symbol.LayoutAligned
	}
	m, _ := symbol.StructImageSize(other, fields)
	if layout == symbol.LayoutAligned {
		return fmt.Errorf("client.%s: %s is a %d-byte struct; the fields give %d bytes aligned "+
			"(TC3 default) or %d packed; a pack_mode '0'/'1' DUT needs SetPackMode(symbol.LayoutPacked)",
			op, name, size, n, m)
	}
	return fmt.Errorf("client.%s: %s is a %d-byte struct; the fields give %d bytes packed or %d aligned; "+
		"the TC3 default DUT layout needs SetPackMode(symbol.LayoutAligned)",
		op, name, size, n, m)
}

// ReadStruct reads a struct symbol and decodes it
// field by field, positionally matching fields.
// The layout is the client's pack mode (SetPackMode).
func (c *Client) ReadStruct(name string, fields ...symbol.StructField) ([]any, error) {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return nil, err
	}
	if entry.DataType != symbol.BIGTYPE {
		return nil, fmt.Errorf("client.ReadStruct: %s is %s (0x%X), not a BIGTYPE struct",
			name, symbol.DataTypeName(entry.DataType), entry.DataType)
	}
	layout := c.structPackMode()
	if err := checkStructSize("ReadStruct", name, entry.Size, fields, layout); err != nil {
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
	return symbol.DecodeStructValue(layout, fields, data)
}

// WriteStruct encodes the fields' values and writes
// the image by handle; the layout is the client's pack
// mode (SetPackMode), the TC3 default when unset.
func (c *Client) WriteStruct(name string, fields ...symbol.StructField) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	if entry.DataType != symbol.BIGTYPE {
		return fmt.Errorf("client.WriteStruct: %s is %s (0x%X), not a BIGTYPE struct",
			name, symbol.DataTypeName(entry.DataType), entry.DataType)
	}
	layout := c.structPackMode()
	if err := checkStructSize("WriteStruct", name, entry.Size, fields, layout); err != nil {
		return err
	}
	data, err := symbol.EncodeStructValue(layout, fields, symbol.FieldValues(fields))
	if err != nil {
		return err
	}
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}
