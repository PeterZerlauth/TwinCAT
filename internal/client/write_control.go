package client

import (
	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// WriteControl writes the target device's state
// (CmdWriteControl).
func (c *Client) WriteControl(adsState, devState uint16, data []byte) error {
	req := ads.WriteControlRequest{
		AdsState: adsState,
		DevState: devState,
		Data:     data,
	}
	_, _, err := c.request(ads.CmdWriteControl, req.Encode())
	return err
}
