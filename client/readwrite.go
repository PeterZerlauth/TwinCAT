package client

import (
	"errors"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// ReadWrite performs one atomic read+write against an arbitrary index
// group (CmdReadWrite): the 16-byte request header {group, offset,
// readSize, writeSize} followed by writeData. It returns the data read
// back from the server; a longer response is a protocol violation and
// fails with ads.ErrInvalidSize (the C++ client rejects it the same way).
// This is the Go counterpart of AdsSyncReadWriteReqEx2 — the read buffer
// is the returned slice instead of a caller-allocated one.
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
	_, respPayload, err := c.request(dst, ads.CmdReadWrite, req.Encode())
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
		if group == ads.IGrpSymValByHnd && rwr.Result == uint32(ads.ErrSymbolNotFound.Code) {
			c.invalidateHandle(offset)
		}
		return nil, ads.Check(rwr.Result, "client.ReadWrite")
	}
	if uint32(len(rwr.Data)) > readSize {
		return nil, ads.Check(ads.ErrInvalidSize.Code, "client.ReadWrite")
	}
	return rwr.Data, nil
}

// ReadWriteByHandle atomically writes writeData to the value behind handle
// (index group 0xF005, IGrpSymValByHnd) and returns the value as read back
// after the write — one round-trip where WriteByHandle + ReadByHandle would
// take two, with the write-then-read ordering the server guarantees under a
// single table lock. The server requires writeData to match the symbol's
// size exactly and refuses read-only symbols; a missing handle invalidates
// its cache entries.
func (c *Client) ReadWriteByHandle(handle, readSize uint32, writeData []byte) ([]byte, error) {
	return c.ReadWrite(ads.IGrpSymValByHnd, handle, readSize, writeData)
}
