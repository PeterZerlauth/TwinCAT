package client

import (
	"encoding/binary"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// WriteControl writes the target device's state
// (CmdWriteControl). Device errors ride in the
// payload Result; a non-zero Result fails here.
func (c *Client) WriteControl(adsState, devState uint16, data []byte) error {
	req := ads.WriteControlRequest{
		AdsState: adsState,
		DevState: devState,
		Data:     data,
	}
	_, respPayload, err := c.request(ads.CmdWriteControl, req.Encode())
	if err != nil {
		return err
	}
	// Servers without a Result field may answer empty;
	// only a present non-zero Result is an error.
	if len(respPayload) >= 4 {
		if result := binary.LittleEndian.Uint32(respPayload[0:4]); result != 0 {
			return ads.Check(result, "client.WriteControl")
		}
	}
	return nil
}
