package client

import (
	"errors"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// ReadWrite performs one atomic read+write (CmdReadWrite) against an
// index group and returns the data read back.
func (c *Client) ReadWrite(group, offset, readSize uint32, writeData []byte) ([]byte, error) {
	dst, err := c.target()
	if err != nil {
		return nil, err
	}

	req := ads.ReadWriteRequest{
		IGroup:    group,
		IOffset:   offset,
		ReadSize:  readSize,
		WriteSize: uint32(len(writeData)),
		WriteData: writeData,
	}

	payload := req.Encode()

	_, respPayload, err := c.request(dst, ads.CmdReadWrite, payload)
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
			rwr.Result == uint32(ads.ErrSymbolNotFound.Code) {
			c.invalidateHandle(offset)
		}
		return nil, ads.Check(rwr.Result, "client.ReadWrite")
	}

	if uint32(len(rwr.Data)) > readSize {
		return nil, ads.Check(ads.ErrInvalidSize.Code, "client.ReadWrite")
	}

	return rwr.Data, nil
}

// ReadWriteByHandle writes writeData to the value behind handle (0xF005)
// and returns the value read back after the write.
func (c *Client) ReadWriteByHandle(handle, readSize uint32, writeData []byte) ([]byte, error) {
	return c.ReadWrite(ads.IGrpSymValByHnd, handle, readSize, writeData)
}
