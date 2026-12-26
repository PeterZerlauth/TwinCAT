package client

import (
	"errors"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Read reads a symbol's whole value and decodes it
// with its data type.
func (c *Client) Read(name string) (any, error) {
	entry, err := c.symInfoFor(name)
	if err != nil {
		return nil, err
	}
	data, err := c.ReadByHandle(entry.IOffset, entry.Size)
	if err != nil {
		return nil, err
	}
	return ads.DecodeValue(entry.DataType, data)
}

// ReadRaw performs one raw read against an arbitrary
// index group (CmdRead); the data is clamped to size.
func (c *Client) ReadRaw(indexGroup, indexOffset, size uint32) ([]byte, error) {
	dst, err := c.target()
	if err != nil {
		return nil, err
	}
	req := ads.ReadRequest{IGroup: indexGroup, IOffset: indexOffset, Size: size}
	_, respPayload, err := c.request(dst, ads.CmdRead, req.Encode())
	if err != nil {
		if indexGroup == ads.IGrpSymValByHnd && errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateHandle(indexOffset)
		}
		return nil, err
	}
	rr, err := ads.ParseReadResponse(respPayload)
	if err != nil {
		return nil, err
	}
	if rr.Result != 0 {
		if indexGroup == ads.IGrpSymValByHnd && rr.Result == uint32(ads.ErrSymbolNotFound.Code) {
			c.invalidateHandle(indexOffset)
		}
		return nil, ads.Check(rr.Result, "client.ReadRaw")
	}
	if uint32(len(rr.Data)) > size {
		return nil, ads.Check(ads.ErrInvalidSize.Code, "client.ReadRaw")
	}
	return rr.Data, nil
}

// ReadByHandle reads size bytes behind handle (0xF005);
// a missing handle invalidates its cache entries.
func (c *Client) ReadByHandle(handle uint32, size uint32) ([]byte, error) {
	return c.ReadRaw(ads.IGrpSymValByHnd, handle, size)
}

// ReadByName reads size bytes behind name (0xF004);
// the name rides after the 12-byte request header.
func (c *Client) ReadByName(name string, size uint32) ([]byte, error) {
	if name == "" {
		return nil, fmt.Errorf("client: empty symbol name")
	}
	dst, err := c.target()
	if err != nil {
		return nil, err
	}
	req := ads.ReadRequest{IGroup: ads.IGrpSymValByName, Size: size}
	payload := append(req.Encode(), []byte(name)...)
	_, respPayload, err := c.request(dst, ads.CmdRead, payload)
	if err != nil {
		if errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateName(name)
		}
		return nil, err
	}
	rr, err := ads.ParseReadResponse(respPayload)
	if err != nil {
		return nil, err
	}
	if rr.Result != 0 {
		if rr.Result == uint32(ads.ErrSymbolNotFound.Code) {
			c.invalidateName(name)
		}
		return nil, ads.Check(rr.Result, "client.ReadByName")
	}
	if uint32(len(rr.Data)) > size {
		return nil, ads.Check(ads.ErrInvalidSize.Code, "client.ReadByName")
	}
	return rr.Data, nil
}
