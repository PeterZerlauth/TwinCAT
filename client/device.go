package client

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// DeviceInfo describes an ADS device as reported by CmdReadDeviceInfo: the
// 24-byte payload {result, version u8, revision u8, build u16, name[16]
// NUL-padded}.
type DeviceInfo struct {
	Name     string
	Version  uint8
	Revision uint8
	Build    uint16
}

// ReadDeviceInfo queries the target device's identity (CmdReadDeviceInfo,
// empty payload).
func (c *Client) ReadDeviceInfo() (DeviceInfo, error) {
	dst, err := c.target()
	if err != nil {
		return DeviceInfo{}, err
	}
	_, respPayload, err := c.request(dst, ads.CmdReadDeviceInfo, ads.ReadDeviceInfoRequest{}.Encode())
	if err != nil {
		return DeviceInfo{}, err
	}
	dr, err := ads.ParseDeviceInfoResponse(respPayload)
	if err != nil {
		return DeviceInfo{}, err
	}
	if dr.Result != 0 {
		return DeviceInfo{}, ads.Check(dr.Result, "client.ReadDeviceInfo")
	}
	return DeviceInfo{
		Name:     dr.Name,
		Version:  dr.Version,
		Revision: dr.Revision,
		Build:    dr.Build,
	}, nil
}
