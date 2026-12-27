package client

import (
	"errors"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Write encodes v with the symbol's data type and
// writes the whole value by handle.
func (c *Client) Write(name string, v any) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	var data []byte
	switch entry.DataType {
	case ads.DTString:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("client.Write: %s is a STRING, got %T", name, v)
		}
		data, err = ads.EncodePlcString(s, int(entry.Size))
	case ads.DTWString:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("client.Write: %s is a WSTRING, got %T", name, v)
		}
		data, err = ads.EncodePlcWString(s, int(entry.Size))
	case ads.DTBigType:
		// Raw memory image; the exact-size check runs
		// client-side (the server rejects mismatches).
		b, ok := v.([]byte)
		if !ok {
			return fmt.Errorf("client.Write: %s is a BIGTYPE, got %T", name, v)
		}
		if len(b) != int(entry.Size) {
			return fmt.Errorf("client.Write: %s is a BIGTYPE of %d bytes, got %d",
				name, entry.Size, len(b))
		}
		data, err = ads.EncodeValue(entry.DataType, v)
	default:
		data, err = ads.EncodeValue(entry.DataType, v)
	}
	if err != nil {
		return err
	}
	return c.WriteByHandle(entry.IOffset, data)
}

// WriteRaw writes data to an arbitrary index group
// (CmdWrite): header {group, offset, len} + data.
func (c *Client) WriteRaw(indexGroup, indexOffset uint32, data []byte) error {
	dst, err := c.target()
	if err != nil {
		return err
	}
	req := ads.WriteRequest{IGroup: indexGroup, IOffset: indexOffset, Size: uint32(len(data))}
	_, respPayload, err := c.requestSplit(dst, ads.CmdWrite, req.EncodeHeader(), data)
	if err != nil {
		if indexGroup == ads.IGrpSymValByHnd && errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateHandle(indexOffset)
		}
		return err
	}
	wr, err := ads.ParseWriteResponse(respPayload)
	if err != nil {
		return err
	}
	if wr.Result != 0 {
		if indexGroup == ads.IGrpSymValByHnd && wr.Result == uint32(ads.ErrSymbolNotFound.Code) {
			c.invalidateHandle(indexOffset)
		}
		return ads.Check(wr.Result, "client.WriteRaw")
	}
	return nil
}

// WriteByHandle writes data to the value behind
// handle (0xF005); size must match exactly.
func (c *Client) WriteByHandle(handle uint32, data []byte) error {
	return c.WriteRaw(ads.IGrpSymValByHnd, handle, data)
}

// WriteByName writes data to the value behind name,
// resolving the name to a handle first.
func (c *Client) WriteByName(name string, data []byte) error {
	handle, err := c.CreateVariableHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}
