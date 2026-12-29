// adstool: Go port of the C++ AdsTool CLI.
package main

// cmd_license.go — port of LicenseAccess (LicenseAccess.cpp): the
// TwinCAT license online-info table and the platform/system/volume ids.

import (
	"encoding/binary"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// licenseRecordSize is sizeof(TcLicenseOnlineInfo): a 16-byte id, an
// int64 expiry, four u32 counters and a trailing u64.
const licenseRecordSize = 48

// tcLicenseOnlineInfo ports the wire fields ShowOnlineInfo prints:
// the licenseId echoed back, the instance count and the result code.
type tcLicenseOnlineInfo struct {
	licenseId [16]byte
	nCount    uint32
	nResult   uint32
}

// parseLicenseRecord decodes one 48-byte record at off in data.
func parseLicenseRecord(data []byte, off int) tcLicenseOnlineInfo {
	var l tcLicenseOnlineInfo
	copy(l.licenseId[:], data[off:off+16])
	l.nCount = binary.LittleEndian.Uint32(data[off+24:])
	l.nResult = binary.LittleEndian.Uint32(data[off+32:])
	return l
}

// printCStrField ports the "NUL-terminate then print" pair of
// ShowName/ShowOrderNo: a bufSize-byte zero-filled buffer whose last
// byte is forced to NUL, printed up to the first NUL.
func printCStrField(data []byte, bufSize int) {
	if len(data) <= 1 {
		fmt.Print("N/A")
		return
	}
	buf := make([]byte, bufSize)
	copy(buf, data)
	buf[bufSize-1] = 0
	end := 0
	for end < bufSize && buf[end] != 0 {
		end++
	}
	fmt.Print(string(buf[:end]))
}

// showOrderNo ports TcLicenseOnlineInfo::ShowOrderNo: reads the
// 16-byte order number at 0x0101000D, echoing the licenseId.
func showOrderNo(device *client.Client, lic tcLicenseOnlineInfo) int {
	data, err := device.ReadWrite(0x0101000D, 0, 16, lic.licenseId[:])
	if err != nil {
		status := requestErr(err)
		logError("ShowOrderNo(): failed with: 0x" +
			hex(uint64(status)) + "\n")
		return 1
	}
	printCStrField(data, 16)
	return 0
}

// showName ports TcLicenseOnlineInfo::ShowName: reads the 64-byte
// license name at 0x0101000C, echoing the licenseId.
func showName(device *client.Client, lic tcLicenseOnlineInfo) int {
	data, err := device.ReadWrite(0x0101000C, 0, 64, lic.licenseId[:])
	if err != nil {
		status := requestErr(err)
		logError("ShowName(): failed with: 0x" +
			hex(uint64(status)) + "\n")
		return 1
	}
	printCStrField(data, 64)
	return 0
}

// showInstances ports TcLicenseOnlineInfo::ShowInstances: the count
// in decimal, or "CPU" when zero.
func showInstances(lic tcLicenseOnlineInfo) {
	if lic.nCount != 0 {
		fmt.Print(dec(uint64(lic.nCount)))
	} else {
		fmt.Print("CPU")
	}
}

// showStatus ports TcLicenseOnlineInfo::ShowStatus: known result
// codes map to names, anything else prints as 0x<hex>.
func showStatus(lic tcLicenseOnlineInfo) {
	switch lic.nResult {
	case 0:
		fmt.Print("Valid")
	case 515:
		fmt.Print("Valid (Pending)")
	case 596:
		fmt.Print("Valid (Trial)")
	case 597:
		fmt.Print("Valid (OEM)")
	default:
		fmt.Print("0x" + hex(uint64(lic.nResult)))
	}
}

// showOnlineInfo ports LicenseAccess::ShowOnlineInfo: the license
// count, then one line per license. The per-license failure logs
// reuse the stale outer status (always 0), matching the C++ bug.
func showOnlineInfo(device *client.Client) int {
	countData, err := device.Read(0x01010006, 0, 4)
	if err != nil {
		status := requestErr(err)
		logError("ShowOnlineInfo(): read license count failed with: 0x" +
			hex(uint64(status)) + "\n")
		return 1
	}
	if len(countData) != 4 {
		logError("ShowOnlineInfo(): corrupt license count length: " +
			dec(uint64(len(countData))) + "\n")
		return 1
	}
	licenseCount := uint64(binary.LittleEndian.Uint32(countData))
	if licenseCount == 0 {
		logWarn("ShowOnlineInfo(): no license available\n")
		return 0
	}
	bufferSize := uint64(licenseRecordSize) * licenseCount
	data, err := device.Read(0x01010006, 0, uint32(bufferSize))
	if err != nil {
		status := requestErr(err)
		logError("ShowOnlineInfo(): failed with: 0x" +
			hex(uint64(status)) + "\n")
		return 1
	}
	if uint64(len(data)) != bufferSize {
		logError("ShowOnlineInfo(): read unexpected number of bytes: 0x" +
			hex(uint64(len(data))) + ", expected: 0x" +
			hex(bufferSize) + "\n")
		return 1
	}
	fmt.Print("OrderNo.;Instances;Status;License\n")
	for i := uint64(0); i < licenseCount; i++ {
		lic := parseLicenseRecord(data, int(i*licenseRecordSize))
		if showOrderNo(device, lic) != 0 {
			logError("ShowOnlineInfo(): reading order number failed " +
				"with: 0x0\n") // stale status, C++ bug
			return 1
		}
		fmt.Print(";")
		showInstances(lic)
		fmt.Print(";")
		showStatus(lic)
		fmt.Print(";")
		if showName(device, lic) != 0 {
			logError("ShowOnlineInfo(): reading license name failed " +
				"with: 0x0\n") // stale status, C++ bug
			return 1
		}
		fmt.Print("\n")
	}
	return 0
}

// showPlatformId ports LicenseAccess::ShowPlatformId: the u16 at
// 0x01010004 offset 2, printed in decimal.
func showPlatformId(device *client.Client) int {
	data, err := device.Read(0x01010004, 0x2, 2)
	if err != nil {
		status := requestErr(err)
		logError("ShowPlatformId(): failed with: 0x" +
			hex(uint64(status)) + "\n")
		return 1
	}
	if len(data) != 2 {
		logError("ShowPlatformId(): corrupt platform id length: " +
			dec(uint64(len(data))) + "\n")
		return 1
	}
	fmt.Println(binary.LittleEndian.Uint16(data))
	return 0
}

// showSystemId ports LicenseAccess::ShowSystemId: the 16-byte system
// id at 0x01010004 offset 1, printed as a swapped dashed hex string.
func showSystemId(device *client.Client) int {
	data, err := device.Read(0x01010004, 0x1, 16)
	if err != nil {
		status := requestErr(err)
		logError("ShowSystemId(): failed with: 0x" +
			hex(uint64(status)) + "\n")
		return 1
	}
	if len(data) != 16 {
		logError("ShowSystemId(): corrupt system id length: " +
			dec(uint64(len(data))) + "\n")
		return 1
	}
	fmt.Printf("%02X%02X%02X%02X-%02X%02X-%02X%02X-%02X%02X"+
		"-%02X%02X%02X%02X%02X%02X\n",
		data[3], data[2], data[1], data[0],
		data[5], data[4], data[7], data[6],
		data[8], data[9], data[10], data[11],
		data[12], data[13], data[14], data[15])
	return 0
}

// showVolumeNo ports LicenseAccess::ShowVolumeNo: the u32 at
// 0x01010004 offset 5, printed in decimal.
func showVolumeNo(device *client.Client) int {
	data, err := device.Read(0x01010004, 0x5, 4)
	if err != nil {
		status := requestErr(err)
		logError("ShowVolumeNo(): failed with: 0x" +
			hex(uint64(status)) + "\n")
		return 1
	}
	if len(data) != 4 {
		logError("ShowVolumeNo(): corrupt volume number length: " +
			dec(uint64(len(data))) + "\n")
		return 1
	}
	fmt.Println(binary.LittleEndian.Uint32(data))
	return 0
}

// runLicense ports RunLicense: the device is constructed before the
// command pop (eager member init); default port 30.
func runLicense(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	device := newClient(gw, netId, portOr(port, 30))
	defer device.Close()
	command := args.popString("")
	switch command {
	case "onlineinfo":
		return showOnlineInfo(device)
	case "platformid":
		return showPlatformId(device)
	case "systemid":
		return showSystemId(device)
	case "volumeno":
		return showVolumeNo(device)
	}
	logError("RunLicense(): Unknown license command '" + command +
		"'\n")
	return -1
}
