package client

import (
	"errors"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// WriteAny encodes v with the symbol's data type and
// writes the whole value by handle.
func (c *Client) WriteAny(name string, v any) error {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return err
	}
	var data []byte
	switch entry.DataType {
	case symbol.STRING:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("client.WriteAny: %s is a STRING, got %T", name, v)
		}
		data, err = symbol.EncodePlcString(s, int(entry.Size))
	case symbol.WSTRING:
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("client.WriteAny: %s is a WSTRING, got %T", name, v)
		}
		data, err = symbol.EncodePlcWString(s, int(entry.Size))
	case symbol.BIGTYPE:
		// Raw memory image; the exact-size check runs
		// client-side (the server rejects mismatches).
		b, ok := v.([]byte)
		if !ok {
			return fmt.Errorf("client.WriteAny: %s is a BIGTYPE, got %T", name, v)
		}
		if len(b) != int(entry.Size) {
			return fmt.Errorf("client.WriteAny: %s is a BIGTYPE of %d bytes, got %d",
				name, entry.Size, len(b))
		}
		data, err = symbol.EncodeValue(entry.DataType, v)
	default:
		data, err = symbol.EncodeValue(entry.DataType, v)
	}
	if err != nil {
		return err
	}
	// The upload's IOffset is not always a handle (TC3
	// reports addresses); resolve the real one via 0xF003.
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}

// Write writes data to an arbitrary index group
// (CmdWrite): header {group, offset, len} + data.
func (c *Client) Write(indexGroup, indexOffset uint32, data []byte) error {
	req := ads.WriteRequest{IGroup: indexGroup, IOffset: indexOffset, Size: uint32(len(data))}
	_, respPayload, err := c.requestSplit(ads.CmdWrite, req.EncodeHeader(), data)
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
		if indexGroup == ads.IGrpSymValByHnd && wr.Result == ads.ErrSymbolNotFound.Code {
			c.invalidateHandle(indexOffset)
		}
		return ads.Check(wr.Result, "client.Write")
	}
	return nil
}

// WriteByHandle writes data to the value behind
// handle (0xF005); size must match exactly.
func (c *Client) WriteByHandle(handle uint32, data []byte) error {
	return c.Write(ads.IGrpSymValByHnd, handle, data)
}

// WriteByName writes data to the value behind name,
// resolving the name to a handle first.
func (c *Client) WriteByName(name string, data []byte) error {
	handle, err := c.CreateHandle(name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(handle, data)
}
