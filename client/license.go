package client

import (
	"encoding/binary"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// TcLicenseOnlineInfo is one license's online record
// (C++ TcLicenseOnlineInfo, 48 bytes on the wire).
type TcLicenseOnlineInfo struct {
	LicenseId  [16]byte
	ExpireTime int64
	Count      uint32
	Used       uint32
	Result     uint32
	VolumeNo   uint32
	Ignored    uint64
}

// LicensePlatformID reads the license platform ID.
func (c *Client) LicensePlatformID() (uint16, error) {
	blob, err := c.Read(ads.IGrpLicensePlatformInfo, 2, 2)
	if err != nil {
		return 0, err
	}
	if len(blob) != 2 {
		return 0, ads.Check(ads.ErrInvalidData.Code, "client.LicensePlatformID")
	}
	return binary.LittleEndian.Uint16(blob), nil
}

// LicenseSystemID reads the 16-byte license system ID.
func (c *Client) LicenseSystemID() ([16]byte, error) {
	var id [16]byte
	blob, err := c.Read(ads.IGrpLicensePlatformInfo, 1, 16)
	if err != nil {
		return id, err
	}
	if len(blob) != 16 {
		return id, ads.Check(ads.ErrInvalidData.Code, "client.LicenseSystemID")
	}
	copy(id[:], blob)
	return id, nil
}

// LicenseVolumeNo reads the license volume number.
func (c *Client) LicenseVolumeNo() (uint32, error) {
	blob, err := c.Read(ads.IGrpLicensePlatformInfo, 5, 4)
	if err != nil {
		return 0, err
	}
	if len(blob) != 4 {
		return 0, ads.Check(ads.ErrInvalidData.Code, "client.LicenseVolumeNo")
	}
	return binary.LittleEndian.Uint32(blob), nil
}

// LicenseOnlineInfo reads the license list: the record
// count first, then one 48-byte record per license. An
// empty list yields no records and no error.
func (c *Client) LicenseOnlineInfo() ([]TcLicenseOnlineInfo, error) {
	cntBlob, err := c.Read(ads.IGrpLicenseList, 0, 4)
	if err != nil {
		return nil, err
	}
	if len(cntBlob) != 4 {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.LicenseOnlineInfo")
	}
	count := binary.LittleEndian.Uint32(cntBlob)
	if count == 0 {
		return nil, nil
	}
	// Guard the record-blob size against uint32 wrap
	// before asking the device for it.
	const maxCount = (1 << 31) / 48
	if count > maxCount {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.LicenseOnlineInfo")
	}
	blob, err := c.Read(ads.IGrpLicenseList, 0, count*48)
	if err != nil {
		return nil, err
	}
	if len(blob) != int(count*48) {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.LicenseOnlineInfo")
	}
	infos := make([]TcLicenseOnlineInfo, 0, count)
	for i := uint32(0); i < count; i++ {
		rec := blob[i*48 : (i+1)*48]
		var info TcLicenseOnlineInfo
		copy(info.LicenseId[:], rec[0:16])
		info.ExpireTime = int64(binary.LittleEndian.Uint64(rec[16:24]))
		info.Count = binary.LittleEndian.Uint32(rec[24:28])
		info.Used = binary.LittleEndian.Uint32(rec[28:32])
		info.Result = binary.LittleEndian.Uint32(rec[32:36])
		info.VolumeNo = binary.LittleEndian.Uint32(rec[36:40])
		info.Ignored = binary.LittleEndian.Uint64(rec[40:48])
		infos = append(infos, info)
	}
	return infos, nil
}

// LicenseName reads a license's display name by its ID;
// an unknown or empty answer yields an empty string.
func (c *Client) LicenseName(licenseID [16]byte) (string, error) {
	return c.licenseText(ads.IGrpLicenseName, 64, licenseID)
}

// LicenseOrderNo reads a license's order number by its
// ID; an unknown or empty answer yields an empty string.
func (c *Client) LicenseOrderNo(licenseID [16]byte) (string, error) {
	return c.licenseText(ads.IGrpLicenseOrderNo, 16, licenseID)
}

// licenseText reads one NUL-terminated license string:
// the 16-byte license ID rides as write data.
func (c *Client) licenseText(group, readSize uint32, licenseID [16]byte) (string, error) {
	blob, err := c.ReadWrite(group, 0, readSize, licenseID[:])
	if err != nil {
		return "", err
	}
	return nulString(blob), nil
}

// nulString decodes a NUL-terminated device string; a
// missing terminator keeps the whole buffer.
func nulString(b []byte) string {
	for i, ch := range b {
		if ch == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
