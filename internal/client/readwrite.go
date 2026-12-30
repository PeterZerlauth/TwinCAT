package client

import (
	"encoding/binary"
	"errors"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// ReadWrite performs one atomic read+write
// (CmdReadWrite), returning the data read back.
func (c *Client) ReadWrite(group, offset, readSize uint32, writeData []byte) ([]byte, error) {
	req := ads.ReadWriteRequest{
		IGroup:    group,
		IOffset:   offset,
		ReadSize:  readSize,
		WriteSize: uint32(len(writeData)),
	}

	// Split-send: header + data land in one frame copy,
	// skipping Encode()'s intermediate payload buffer.
	_, respPayload, err := c.requestSplit(ads.CmdReadWrite, req.EncodeHeader(), writeData)
	if err != nil {
		if group == ads.IGrpSymValByHnd && errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateHandle(offset)
		}
		return nil, err
	}

	rwr, err := ads.ParseReadWriteResponse(respPayload)
	if err != nil {
		return nil, err
	}

	if rwr.Result != 0 {
		if group == ads.IGrpSymValByHnd &&
			rwr.Result == ads.ErrSymbolNotFound.Code {
			c.invalidateHandle(offset)
		}
		return nil, ads.Check(rwr.Result, "client.ReadWrite")
	}

	if uint32(len(rwr.Data)) > readSize {
		return nil, ads.Check(ads.ErrInvalidSize.Code, "client.ReadWrite")
	}

	return rwr.Data, nil
}

// ReadWriteByHandle writes data at a handle, returning
// the value read back.
func (c *Client) ReadWriteByHandle(handle, readSize uint32, writeData []byte) ([]byte, error) {
	return c.ReadWrite(ads.IGrpSymValByHnd, handle, readSize, writeData)
}

// readWriteInto sends one CmdReadWrite and decodes the
// read-back data into buf; returns bytes and result code.
func (c *Client) readWriteInto(header, writeData, buf []byte) (n int, result uint32, err error) {
	f, err := c.roundTrip(ads.CmdReadWrite, header, writeData, buf, respPrefixMax)
	if err != nil {
		return 0, 0, err
	}
	if f.pfxLen == 0 {
		rwr, perr := ads.ParseReadWriteResponse(f.payload)
		if perr != nil {
			return 0, 0, perr
		}
		if rwr.Result != 0 {
			return 0, rwr.Result, nil
		}
		return 0, 0, ads.Check(ads.ErrInvalidSize.Code, "client.readWriteInto")
	}
	result = binary.LittleEndian.Uint32(f.prefix[0:4])
	if result != 0 {
		return 0, result, nil
	}
	return len(f.payload), 0, nil
}

// ReadWriteInto performs one atomic read+write
// (CmdReadWrite), decoding the read-back into buf.
func (c *Client) ReadWriteInto(group, offset uint32, writeData, buf []byte) (int, error) {
	if buf == nil {
		return 0, errNilBuffer
	}
	req := ads.ReadWriteRequest{
		IGroup:    group,
		IOffset:   offset,
		ReadSize:  uint32(len(buf)),
		WriteSize: uint32(len(writeData)),
	}
	n, result, err := c.readWriteInto(req.EncodeHeader(), writeData, buf)
	if err != nil {
		if group == ads.IGrpSymValByHnd && errors.Is(err, ads.ErrSymbolNotFound) {
			c.invalidateHandle(offset)
		}
		return 0, err
	}
	if result != 0 {
		if group == ads.IGrpSymValByHnd && result == ads.ErrSymbolNotFound.Code {
			c.invalidateHandle(offset)
		}
		return 0, ads.Check(result, "client.ReadWriteInto")
	}
	return n, nil
}

// ReadWriteByHandleInto writes data at a handle, decoding
// the value read back into buf.
func (c *Client) ReadWriteByHandleInto(handle uint32, writeData, buf []byte) (int, error) {
	return c.ReadWriteInto(ads.IGrpSymValByHnd, handle, writeData, buf)
}
