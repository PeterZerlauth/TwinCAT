// adstool: Go port of the C++ AdsTool CLI.
package main

// cmd_rtime.go — port of RTimeAccess (RTimeAccess.cpp).

import (
	"encoding/binary"
	"fmt"
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// RTime index offsets; the index group is CmdReadDeviceInfo.
const (
	rtimeCpuSettings  = 0xd
	rtimeReadLatency  = 0x2
	rtimeResetLatency = 0xb
)

// rTimeCpuSettings ports struct RTimeCpuSettings (32 wire bytes).
type rTimeCpuSettings struct {
	nWinCPUs     uint32
	nNonWinCPUs  uint32
	affinityMask uint64
	nRtCpus      uint32
	nCpuType     uint32
	nCpuFamily   uint32
	nCpuFreq     uint32
}

// parseRTimeCpuSettings decodes the 32-byte little-endian form.
func parseRTimeCpuSettings(b []byte) rTimeCpuSettings {
	return rTimeCpuSettings{
		nWinCPUs:     binary.LittleEndian.Uint32(b[0:]),
		nNonWinCPUs:  binary.LittleEndian.Uint32(b[4:]),
		affinityMask: binary.LittleEndian.Uint64(b[8:]),
		nRtCpus:      binary.LittleEndian.Uint32(b[16:]),
		nCpuType:     binary.LittleEndian.Uint32(b[20:]),
		nCpuFamily:   binary.LittleEndian.Uint32(b[24:]),
		nCpuFreq:     binary.LittleEndian.Uint32(b[28:]),
	}
}

// runRTime ports RunRTime (main.cpp). Default port 200.
func runRTime(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	command, _ := args.popCString("rtime command is missing")
	device := newClient(gw, netId, portOr(port, 200))
	defer device.Close()

	switch command {
	case "read-latency":
		return showLatency(device, rtimeReadLatency)
	case "reset-latency":
		return showLatency(device, rtimeResetLatency)
	case "set-shared-cores":
		sharedCores := uint32(args.popUint(
			"Number of shared cores is missing", 32))
		return setSharedCores(device, netId, gw, sharedCores)
	default:
		// C++ has NO space before the quote (parity quirk)
		logError("RunRTime(): Unknown rtime command'" +
			command + "'\n")
		return -1
	}
}

// readCpuSettings ports RTimeAccess::ReadCpuSettings: a failed or
// short read logs and throws (exit via the AdsException model).
func readCpuSettings(device *client.Client) rTimeCpuSettings {
	data, err := device.Read(uint32(ads.CmdReadDeviceInfo),
		rtimeCpuSettings, 32)
	if err != nil {
		status := requestErr(err)
		logError("ReadCpuSettings(): failed with: 0x" +
			strconv.FormatUint(uint64(status), 16) + "\n")
		panic(adsErr{status})
	}
	if len(data) != 32 {
		logError("ReadCpuSettings(): corrupt response length: " +
			strconv.Itoa(len(data)) + "\n")
		panic(adsErr{1798})
	}
	return parseRTimeCpuSettings(data)
}

// printCpuSettings ports the RTimeCpuSettings operator<<: hex mode
// persists from dwAffinityMask through nCpuFamily (no padding).
func printCpuSettings(s rTimeCpuSettings) {
	dec := func(v uint32) string {
		return strconv.FormatUint(uint64(v), 10)
	}
	hex := func(v uint32) string {
		return strconv.FormatUint(uint64(v), 16)
	}
	fmt.Print("nWinCPUs: " + dec(s.nWinCPUs) + "\n" +
		"nNonWinCPUs: " + dec(s.nNonWinCPUs) + "\n" +
		"dwAffinityMask: 0x" +
		strconv.FormatUint(s.affinityMask, 16) + "\n" +
		"nRtCpus: " + dec(s.nRtCpus) + "\n" +
		"nCpuType: 0x" + hex(s.nCpuType) + "\n" +
		"nCpuFamily: 0x" + hex(s.nCpuFamily) + "\n" +
		"nCpuFreq: " + dec(s.nCpuFreq) + "\n")
}

// showLatencyCPU ports RTimeAccess::ShowLatency(offset, cpuId):
// writes the cpuId, reads 12 latency bytes, prints "id: c m l".
func showLatencyCPU(device *client.Client, indexOffset uint32,
	cpuId uint32) int {
	var wb [4]byte
	binary.LittleEndian.PutUint32(wb[:], cpuId)
	data, err := device.ReadWrite(uint32(ads.CmdReadDeviceInfo),
		indexOffset, 12, wb[:])
	id := strconv.FormatUint(uint64(cpuId), 10)
	if err != nil {
		status := requestErr(err)
		logError("ShowLatency(" + id + "): failed with: 0x" +
			strconv.FormatUint(uint64(status), 16) + "\n")
		return int(status)
	}
	if len(data) != 12 {
		logError("ShowLatency(" + id +
			"): corrupt response length: " +
			strconv.Itoa(len(data)) + "\n")
		return 1798
	}
	u32 := func(off int) string {
		return strconv.FormatUint(
			uint64(binary.LittleEndian.Uint32(data[off:])), 10)
	}
	fmt.Println(id + ": " + u32(0) + " " + u32(4) + " " + u32(8))
	return 0
}

// showLatency ports RTimeAccess::ShowLatency(offset): print the
// CPU settings, then the latency of every masked CPU (0..63).
func showLatency(device *client.Client, indexOffset uint32) int {
	info := readCpuSettings(device)
	fmt.Print("RTimeCpuSettings:\n")
	printCpuSettings(info)
	for cpuId := 0; cpuId < 64; cpuId++ {
		if info.affinityMask&(1<<uint64(cpuId)) != 0 {
			showLatencyCPU(device, indexOffset, uint32(cpuId))
		}
	}
	return 0
}

// setSharedCores ports RTimeAccess::SetSharedCores: 0xffffffff is
// the "all shared" reset; the write goes to the system service on
// port 10000 (C++ reuses the device local port — Go opens a second
// connection, a documented divergence).
func setSharedCores(device *client.Client, netId ads.NetId,
	gw gatewayConfig, sharedCores uint32) int {
	old := readCpuSettings(device)
	const already = "Requested shared core configuration already " +
		"active, no change applied.\n"
	if sharedCores == 0xffffffff {
		if old.nNonWinCPUs == 0 {
			fmt.Print(already)
			return 1807
		}
	} else if sharedCores == old.nWinCPUs {
		fmt.Print(already)
		return 1807
	}
	c2 := dialRouter(gw)
	if err := c2.Connect(netId.String(), 10000); err != nil {
		c2.Close()
		opErr(err)
	}
	defer c2.Close()
	// Write failures return the status with NO log (C++ parity)
	if err := c2.SetNumProc(sharedCores); err != nil {
		return int(requestErr(err))
	}
	return 0
}
