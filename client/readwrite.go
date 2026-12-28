package client

import (
	"errors"

	"github.com/PeterZerlauth/TwinCAT/ads"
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
