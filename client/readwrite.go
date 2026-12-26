package client

import (
	"errors"
	"log"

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
	log.Printf("[ADS] ReadWrite: group=0x%08X offset=0x%08X readSize=%d writeSize=%d",
		group, offset, readSize, len(writeData))

	dst, err := c.target()
	if err != nil {
		log.Printf("[ADS] ReadWrite: target error: %v", err)
		return nil, err
	}

	log.Printf("[ADS] ReadWrite: target=%v", dst)

	req := ads.ReadWriteRequest{
		IGroup:    group,
		IOffset:   offset,
		ReadSize:  readSize,
		WriteSize: uint32(len(writeData)),
		WriteData: writeData,
	}

	payload := req.Encode()

	log.Printf("[ADS] ReadWrite: TX payload (%d bytes): % X",
		len(payload), payload)

	log.Printf("[ADS] ReadWrite: sending CmdReadWrite")

	_, respPayload, err := c.request(dst, ads.CmdReadWrite, payload)
	if err != nil {
		log.Printf("[ADS] ReadWrite: request failed: %v", err)

		if group == ads.IGrpSymValByHnd && errors.Is(err, ads.ErrSymbolNotFound) {
			log.Printf("[ADS] ReadWrite: invalidating handle=0x%08X", offset)
			c.invalidateHandle(offset)
		}

		return nil, err
	}

	log.Printf("[ADS] ReadWrite: RX response (%d bytes): % X",
		len(respPayload), respPayload)

	rwr, err := ads.ParseReadWriteResponse(respPayload)
	if err != nil {
		log.Printf("[ADS] ReadWrite: response parsing failed: %v", err)
		return nil, err
	}

	log.Printf("[ADS] ReadWrite: ADS result=0x%08X dataLength=%d",
		rwr.Result, len(rwr.Data))

	if rwr.Result != 0 {
		log.Printf("[ADS] ReadWrite: ADS error=0x%08X", rwr.Result)

		if group == ads.IGrpSymValByHnd &&
			rwr.Result == uint32(ads.ErrSymbolNotFound.Code) {
			log.Printf("[ADS] ReadWrite: invalidating handle=0x%08X", offset)
			c.invalidateHandle(offset)
		}

		return nil, ads.Check(rwr.Result, "client.ReadWrite")
	}

	if uint32(len(rwr.Data)) > readSize {
		log.Printf("[ADS] ReadWrite: invalid response size: received=%d expected<=%d",
			len(rwr.Data), readSize)

		return nil, ads.Check(ads.ErrInvalidSize.Code, "client.ReadWrite")
	}

	log.Printf("[ADS] ReadWrite: success data=% X", rwr.Data)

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
