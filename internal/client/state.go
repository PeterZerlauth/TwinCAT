package client

import (
	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// State is a device's ADS state and device state.
type State struct {
	AdsState uint16
	DevState uint16
}

// ReadState reads the target device's state
// (CmdReadState).
func (c *Client) ReadState() (State, error) {
	_, respPayload, err := c.request(ads.CmdReadState, ads.ReadStateRequest{}.Encode())
	if err != nil {
		return State{}, err
	}
	sr, err := ads.ParseStateResponse(respPayload)
	if err != nil {
		return State{}, err
	}
	if sr.Result != 0 {
		return State{}, ads.Check(sr.Result, "client.ReadState")
	}
	return State{AdsState: sr.AdsState, DevState: sr.DevState}, nil
}
