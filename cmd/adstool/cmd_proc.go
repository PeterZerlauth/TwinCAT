// adstool: Go port of the C++ AdsTool CLI.
package main

// cmd_proc.go — port of RunStartProcess (main.cpp).

import (
	"math"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// runStartProcess ports RunStartProcess: SYSTEMSERVICE_STARTPROCESS
// with three NUL-terminated strings. The device is constructed
// BEFORE the arguments are parsed (C++ member-init order).
// Default port 10000.
func runStartProcess(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	device := newClient(gw, netId, portOr(port, 10000))
	defer device.Close()

	params := newParameterList(
		parameterOption{key: "--directory"},
		parameterOption{key: "--hidden", isFlag: true},
	)
	args.parse(params)

	application := args.popString("application is missing")
	if uint64(len(application)) > math.MaxUint32 {
		logError("The length of <application> exceeds its 32bit " +
			"value limit")
		return 1
	}
	directory := params.getString("--directory")
	if uint64(len(directory)) > math.MaxUint32 {
		logError("The length of <directory> exceeds its 32bit " +
			"value limit")
		return 1
	}
	cmdlineArg := args.popString("") // no error message in C++
	if uint64(len(cmdlineArg)) > math.MaxUint32 {
		logError("The length of <commandline> exceeds its 32bit " +
			"value limit")
		return 1
	}

	status := int64(0)
	err := device.StartProcess(application, directory, cmdlineArg,
		params.getBool("--hidden"))
	if err != nil {
		status = requestErr(err)
		failWithHex("RunStartProcess", status)
	}
	return int(status)
}
