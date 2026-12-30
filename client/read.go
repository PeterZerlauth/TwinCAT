package client

import (
	"encoding/binary"
	"errors"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// errNilBuffer: an Into read got a nil destination.
var errNilBuffer = errors.New("client: nil destination buffer")

// ReadAny reads a symbol's whole value and decodes it
// with its data type.
func (c *Client) ReadAny(name string) (any, error) {
	entry, err := c.symInfoFor(name)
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
	return symbol.DecodeValue(entry.DataType, data)
}

// sendRead sends one CmdRead request and validates the
// response; onNotFound drops a stale cache entry on a miss.
func (c *Client) sendRead(payload []byte, size uint32, ctx string, onNotFound func()) ([]byte, error) {
	_, respPayload, err := c.request(ads.CmdRead, payload)
	if err != nil {
		if errors.Is(err, ads.ErrSymbolNotFound) {
			onNotFound()
		}
		return nil, err
	}
	rr, err := ads.ParseReadResponse(respPayload)
	if err != nil {
		return nil, err
	}
	if rr.Result != 0 {
		if rr.Result == ads.ErrSymbolNotFound.Code {
			onNotFound()
		}
		return nil, ads.Check(rr.Result, ctx)
	}
	if uint32(len(rr.Data)) > size {
		return nil, ads.Check(ads.ErrInvalidSize.Code, ctx)
	}
	return rr.Data, nil
}

// Read performs one raw read against an arbitrary
// index group (CmdRead); the data is clamped to size.
func (c *Client) Read(indexGroup, indexOffset, size uint32) ([]byte, error) {
	req := ads.ReadRequest{IGroup: indexGroup, IOffset: indexOffset, Size: size}
	return c.sendRead(req.Encode(), size, "client.Read", func() {
		if indexGroup == ads.IGrpSymValByHnd {
			c.invalidateHandle(indexOffset)
		}
	})
}

// ReadByHandle reads size bytes behind handle (0xF005);
// a missing handle invalidates its cache entries.
func (c *Client) ReadByHandle(handle uint32, size uint32) ([]byte, error) {
	return c.Read(ads.IGrpSymValByHnd, handle, size)
}

// ReadByName reads size bytes behind name (0xF004);
// the NUL-terminated name rides in the write data.
func (c *Client) ReadByName(name string, size uint32) ([]byte, error) {
	if name == "" {
		return nil, errors.New("client: empty symbol name")
	}
	rwReq := ads.ReadWriteRequest{
		IGroup:    ads.IGrpSymValByName,
		ReadSize:  size,
		WriteSize: uint32(len(name) + 1),
	}
	writeData := append([]byte(name), 0)
	_, respPayload, err := c.requestSplit(ads.CmdReadWrite, rwReq.EncodeHeader(), writeData)
	if err != nil {
		if errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateName(name)
		}
		return nil, err
	}
	rwr, err := ads.ParseReadWriteResponse(respPayload)
	if err != nil {
		return nil, err
	}
	if rwr.Result != 0 {
		if rwr.Result == ads.ErrSymbolNotFound.Code {
			c.invalidateName(name)
		}
		return nil, ads.Check(rwr.Result, "client.ReadByName")
	}
	if uint32(len(rwr.Data)) > size {
		return nil, ads.Check(ads.ErrInvalidSize.Code, "client.ReadByName")
	}
	return rwr.Data, nil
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

// ReadByHandleInto reads behind handle (0xF005) into buf,
// returning the bytes decoded.
func (c *Client) ReadByHandleInto(handle uint32, buf []byte) (int, error) {
	if buf == nil {
		return 0, errNilBuffer
	}
	req := ads.ReadRequest{IGroup: ads.IGrpSymValByHnd, IOffset: handle, Size: uint32(len(buf))}
	n, result, err := c.readInto(req.Encode(), buf)
	if err != nil {
		if errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateHandle(handle)
		}
		return 0, err
	}
	if result != 0 {
		if result == ads.ErrSymbolNotFound.Code {
			c.invalidateHandle(handle)
		}
		return 0, ads.Check(result, "client.ReadByHandleInto")
	}
	return n, nil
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
	rwReq := ads.ReadWriteRequest{
		IGroup:    ads.IGrpSymValByName,
		ReadSize:  uint32(len(buf)),
		WriteSize: uint32(len(name) + 1),
	}
	writeData := append([]byte(name), 0)
	n, result, err := c.readWriteInto(rwReq.EncodeHeader(), writeData, buf)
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
