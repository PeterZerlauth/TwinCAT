package client

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// State is a snapshot of a device's ADS state and device state (the two
// u16 values every ADS device reports).
type State struct {
	AdsState uint16
	DevState uint16
}

// GetState reads the target device's state (CmdReadState, empty payload;
// the response is exactly 8 bytes {result, adsState, devState}).
func (c *Client) GetState() (State, error) {
	dst, err := c.target()
	if err != nil {
		return State{}, err
	}
	_, respPayload, err := c.request(dst, ads.CmdReadState, ads.ReadStateRequest{}.Encode())
	if err != nil {
		return State{}, err
	}
	sr, err := ads.ParseStateResponse(respPayload)
	if err != nil {
		return State{}, err
	}
	if sr.Result != 0 {
		return State{}, ads.Check(sr.Result, "client.GetState")
	}
	return State{AdsState: sr.AdsState, DevState: sr.DevState}, nil
}

// SetState requests a new device state (CmdWriteControl). The payload is
// the 8-byte write-control header {adsState, devState, dataLen} plus the
// optional data buffer — some state transitions carry control data (the C++
// AdsSyncWriteControlReq takes none, AdsSyncWriteControlReqEx a buffer);
// any state value below 20 is accepted by a conforming server.
func (c *Client) SetState(adsState, devState uint16, data ...byte) error {
	dst, err := c.target()
	if err != nil {
		return err
	}
	req := ads.WriteControlRequest{AdsState: adsState, DevState: devState, Data: data}
	_, respPayload, err := c.request(dst, ads.CmdWriteControl, req.Encode())
	if err != nil {
		return err
	}
	wr, err := ads.ParseWriteResponse(respPayload)
	if err != nil {
		return err
	}
	if wr.Result != 0 {
		return ads.Check(wr.Result, "client.SetState")
	}
	return nil
}
