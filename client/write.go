package client

import (
	"errors"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Write writes data to an arbitrary index group (CmdWrite): the 12-byte
// request header {group, offset, len(data)} followed by the data. A
// nonzero response Result is returned as an *ads.Error.
func (c *Client) Write(dst ads.Addr, group, offset uint32, data []byte) error {
	req := ads.WriteRequest{IGroup: group, IOffset: offset, Size: uint32(len(data)), Data: data}
	_, respPayload, err := c.request(dst, ads.CmdWrite, req.Encode())
	if err != nil {
		if group == ads.IGrpSymValByHnd && errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateHandle(offset)
		}
		return err
	}
	wr, err := ads.ParseWriteResponse(respPayload)
	if err != nil {
		return err
	}
	if wr.Result != 0 {
		if group == ads.IGrpSymValByHnd && wr.Result == uint32(ads.ErrSymbolNotFound.Code) {
			c.invalidateHandle(offset)
		}
		return ads.Check(wr.Result, "client.Write")
	}
	return nil
}

// WriteByHandle writes data to the value behind handle (index group 0xF005,
// IGrpSymValByHnd). The server requires the data size to match the symbol's
// size exactly and refuses read-only symbols; a missing handle invalidates
// its cache entries.
func (c *Client) WriteByHandle(dst ads.Addr, handle uint32, data []byte) error {
	return c.Write(dst, ads.IGrpSymValByHnd, handle, data)
}

// WriteByName writes data to the value behind name. The server rejects
// direct writes by name (0xF004), so — like AdsLib — the name is first
// resolved to a handle and the write goes by handle.
func (c *Client) WriteByName(dst ads.Addr, name string, data []byte) error {
	handle, err := c.GetHandle(dst, name)
	if err != nil {
		return err
	}
	return c.WriteByHandle(dst, handle, data)
}

// WriteValue encodes v with the symbol's data type (from the cache or one
// SymbolInfo round-trip) and writes the whole value by handle. The encoded
// size always matches the type, satisfying the server's exact-size rule.
func (c *Client) WriteValue(dst ads.Addr, name string, v any) error {
	entry, err := c.symInfoFor(dst, name)
	if err != nil {
		return err
	}
	data, err := ads.EncodeValue(entry.DataType, v)
	if err != nil {
		return err
	}
	return c.WriteByHandle(dst, entry.IOffset, data)
}
