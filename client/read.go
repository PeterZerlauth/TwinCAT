package client

import (
	"encoding/binary"
	"errors"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// errNilBuffer: an Into read got a nil destination.
var errNilBuffer = errors.New("client: nil destination buffer")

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
	req := ads.ReadRequest{IGroup: indexGroup, IOffset: indexOffset, Size: size}
	_, respPayload, err := c.request(ads.CmdRead, req.Encode())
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
		if indexGroup == ads.IGrpSymValByHnd && rr.Result == ads.ErrSymbolNotFound.Code {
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
		return nil, errors.New("client: empty symbol name")
	}
	req := ads.ReadRequest{IGroup: ads.IGrpSymValByName, Size: size}
	payload := append(req.Encode(), []byte(name)...)
	_, respPayload, err := c.request(ads.CmdRead, payload)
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
		if rr.Result == ads.ErrSymbolNotFound.Code {
			c.invalidateName(name)
		}
		return nil, ads.Check(rr.Result, "client.ReadByName")
	}
	if uint32(len(rr.Data)) > size {
		return nil, ads.Check(ads.ErrInvalidSize.Code, "client.ReadByName")
	}
	return rr.Data, nil
}

// readInto sends one CmdRead request and decodes the
// response into buf; returns bytes read and result code.
func (c *Client) readInto(payload, buf []byte) (n int, result uint32, err error) {
	f, err := c.roundTrip(ads.CmdRead, payload, nil, buf, respPrefixMax)
	if err != nil {
		return 0, 0, err
	}
	if f.pfxLen == 0 {
		rr, perr := ads.ParseReadResponse(f.payload)
		if perr != nil {
			return 0, 0, perr
		}
		if rr.Result != 0 {
			return 0, rr.Result, nil
		}
		return 0, 0, ads.Check(ads.ErrInvalidSize.Code, "client.readInto")
	}
	result = binary.LittleEndian.Uint32(f.prefix[0:4])
	if result != 0 {
		return 0, result, nil
	}
	return len(f.payload), 0, nil
}

// ReadRawInto reads an index group straight into buf,
// adding no per-response allocation; buf must be non-nil.
func (c *Client) ReadRawInto(indexGroup, indexOffset uint32, buf []byte) (int, error) {
	if buf == nil {
		return 0, errNilBuffer
	}
	req := ads.ReadRequest{IGroup: indexGroup, IOffset: indexOffset, Size: uint32(len(buf))}
	n, result, err := c.readInto(req.Encode(), buf)
	if err != nil {
		if indexGroup == ads.IGrpSymValByHnd && errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateHandle(indexOffset)
		}
		return 0, err
	}
	if result != 0 {
		if indexGroup == ads.IGrpSymValByHnd && result == ads.ErrSymbolNotFound.Code {
			c.invalidateHandle(indexOffset)
		}
		return 0, ads.Check(result, "client.ReadRawInto")
	}
	return n, nil
}

// ReadByHandleInto reads behind handle (0xF005) into buf,
// returning the bytes decoded.
func (c *Client) ReadByHandleInto(handle uint32, buf []byte) (int, error) {
	return c.ReadRawInto(ads.IGrpSymValByHnd, handle, buf)
}

// ReadByNameInto reads behind name (0xF004) into buf,
// returning the bytes decoded.
func (c *Client) ReadByNameInto(name string, buf []byte) (int, error) {
	if buf == nil {
		return 0, errNilBuffer
	}
	if name == "" {
		return 0, errors.New("client: empty symbol name")
	}
	req := ads.ReadRequest{IGroup: ads.IGrpSymValByName, Size: uint32(len(buf))}
	payload := append(req.Encode(), []byte(name)...)
	n, result, err := c.readInto(payload, buf)
	if err != nil {
		if errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateName(name)
		}
		return 0, err
	}
	if result != 0 {
		if result == ads.ErrSymbolNotFound.Code {
			c.invalidateName(name)
		}
		return 0, ads.Check(result, "client.ReadByNameInto")
	}
	return n, nil
}
