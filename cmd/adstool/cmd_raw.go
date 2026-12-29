// adstool: Go port of the C++ AdsTool CLI.
package main

// cmd_raw.go — port of RunRaw (main.cpp).

import (
	"io"
	"math"
	"os"
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// runRaw ports RunRaw: read and/or write raw index-group data.
// stdin (non-tty) feeds the write buffer. Default port 851.
func runRaw(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	params := newParameterList(parameterOption{key: "--read"})
	args.parse(params)

	group := uint32(args.popUint("IndexGroup is missing", 32))
	offset := uint32(args.popUint("IndexOffset is missing", 32))
	readLen := params.getUint("--read", 0, 64)

	// C++ prints group and offset in hex (std::hex persists)
	logVerbose("read: >" + strconv.FormatUint(readLen, 10) +
		"< group: >" + strconv.FormatUint(uint64(group), 16) +
		"<offset:>" + strconv.FormatUint(uint64(offset), 16) + "<")

	// vector<uint8_t>(readLen): an unreasonable size is bad_alloc
	if readLen > uint64(math.MaxInt32) {
		panic(exErr("std::bad_alloc"))
	}
	readBuffer := make([]byte, readLen)

	var writeBuffer []byte
	if !isStdinTTY() {
		writeBuffer, _ = io.ReadAll(os.Stdin)
	}

	if len(readBuffer) == 0 && len(writeBuffer) == 0 {
		logError("write- and read-size is zero!\n")
		return -1
	}

	device := newClient(gw, netId, portOr(port, 851))
	defer device.Close()

	// ReadReqEx2 truncates the size to its uint32 parameter
	reqLen := uint32(readLen)
	var status int64
	var out []byte
	switch {
	case len(writeBuffer) == 0:
		data, err := device.Read(group, offset, reqLen)
		if err != nil {
			status = requestErr(err)
			break
		}
		out = padTo(data, int(readLen))
	case len(readBuffer) == 0:
		if err := device.Write(group, offset, writeBuffer); err != nil {
			status = requestErr(err)
		}
	default:
		data, err := device.ReadWrite(group, offset, reqLen, writeBuffer)
		if err != nil {
			status = requestErr(err)
			break
		}
		out = padTo(data, int(readLen))
	}

	if status != 0 {
		failWithHex("RunRaw", status)
		return int(status)
	}
	os.Stdout.Write(out)
	return 0 // !std::cout.good() is always false in Go
}

// padTo renders data as exactly n bytes (C++ prints the whole
// pre-sized read buffer, zero-filled beyond bytesRead).
func padTo(data []byte, n int) []byte {
	if len(data) >= n {
		return data[:n]
	}
	out := make([]byte, n)
	copy(out, data)
	return out
}
