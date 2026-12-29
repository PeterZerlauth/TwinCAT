// adstool: Go port of the C++ AdsTool CLI.
package main

// cmd_dc.go — port of MasterDcStatAccess (MasterDcStatAccess.cpp):
// the TwinCAT master DC diagnosis stat table (index group 0x2f).

import (
	"encoding/binary"
	"fmt"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// dcStatGroup is ECADS_IGRP_MASTER_DC_STAT (0x2f).
const dcStatGroup = 0x2f

// dcStat command offsets (ECADS_IOFFS_MASTER_DC_STAT).
const (
	dcStatClear      = 0
	dcStatActivate   = 1
	dcStatDeactivate = 2
)

// dcStatSize is sizeof the anonymous stat struct: four u32 scalars
// (count, pos, neg, maxDiff) plus two 10-entry u32 arrays.
const dcStatSize = 96

// dcStatRowNames are the deviation bucket labels of Print.
var dcStatRowNames = [10]string{
	"1", "2", "5", "10", "20", "50", "100", "200", "500", "\u221e",
}

// dcDiagNames maps a command to the verb its failure log uses.
var dcDiagNames = map[uint32]string{
	dcStatActivate:   "Activating",
	dcStatClear:      "Clearing",
	dcStatDeactivate: "Deactivating",
}

// dcStatRunCommand ports MasterDcStatAccess::RunCommand: a
// zero-length write to the command offset. Failure logs carry no
// trailing newline, unlike every other command's error log.
func dcStatRunCommand(device *client.Client, command uint32) int {
	status := int64(0)
	if err := device.Write(dcStatGroup, command, nil); err != nil {
		status = requestErr(err)
		logError(dcDiagNames[command] +
			" DC diagnosis failed with 0x" + hex(uint64(status)))
	}
	return int(status)
}

// dcStatPrint ports MasterDcStatAccess::Print: reads the 96-byte
// stat struct and prints the neg/pos deviation table. The corrupt
// length log concatenates __FUNCTION__ ("Print") with no space.
func dcStatPrint(device *client.Client) int {
	data, err := device.Read(dcStatGroup, 0, dcStatSize)
	if err != nil {
		status := requestErr(err)
		if status == int64(ads.ErrDeviceInvalidState.Code) {
			logError("Reading DC diagnosis failed with 0x" +
				hex(uint64(status)) +
				". Try activating it first " +
				"('adstool dc-diag activate').")
			return int(status)
		}
		logError("Reading DC diagnosis failed with 0x" +
			hex(uint64(status)))
		return int(status)
	}
	if len(data) != dcStatSize {
		logError("PrintCorrupt ECAT_DC_TIMING_STAT length.\n")
		panic(adsErr{1798})
	}
	var posArr, negArr [10]uint32
	for i := 0; i < 10; i++ {
		posArr[i] = binary.LittleEndian.Uint32(data[16+4*i:])
		negArr[i] = binary.LittleEndian.Uint32(data[56+4*i:])
	}
	neg := binary.LittleEndian.Uint32(data[8:])
	pos := binary.LittleEndian.Uint32(data[4:])
	fmt.Print("Deviation < | Count (neg) | Count (pos)\n")
	for i := 0; i < 10; i++ {
		fmt.Printf("%s | %d | %d\n", dcStatRowNames[i],
			negArr[i], posArr[i])
	}
	fmt.Printf("Sum | %d | %d\n", neg, pos)
	return 0
}

// runDCDiag ports RunDCDiag: the command pops before the device is
// constructed (a missing command never dials); default port 0xffff.
func runDCDiag(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	command := args.popString("dc-diag command is missing " +
		"(activate, deactivate, clear, print)")
	device := newClient(gw, netId, portOr(port, 0xffff))
	defer device.Close()
	switch command {
	case "activate":
		return dcStatRunCommand(device, dcStatActivate)
	case "deactivate":
		return dcStatRunCommand(device, dcStatDeactivate)
	case "clear":
		return dcStatRunCommand(device, dcStatClear)
	case "print":
		return dcStatPrint(device)
	}
	logError("RunDCDiag(): Unknown dc-diag command '" + command +
		"'\n")
	return -1
}
