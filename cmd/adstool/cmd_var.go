// adstool: Go port of the C++ AdsTool CLI.
package main

// cmd_var.go — port of RunVar, PrintAs and the var Write<T>
// (main.cpp).

import (
	"encoding/binary"
	"fmt"
	"os"
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// varTypeSizes ports the RunVar typeMap.
var varTypeSizes = map[string]uint64{
	"BOOL": 1, "BYTE": 1, "WORD": 2, "DWORD": 4, "LWORD": 8,
	"STRING": 255,
}

// runVar ports RunVar: read a typed variable (no value argument)
// or write one. Default port 851.
func runVar(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	params := newParameterList(parameterOption{key: "--type"})
	args.parse(params)

	name := args.popString("Variable name is missing")
	value, hasValue := args.popCString("")
	typeName := params.getString("--type")
	size, ok := varTypeSizes[typeName]
	if !ok {
		logError("RunVar(): Unknown TwinCAT type '" + typeName + "'\n")
		return -1
	}

	device := newClient(gw, netId, portOr(port, 851))
	defer device.Close()
	handle, err := device.CreateHandle(name)
	if err != nil {
		opErr(err)
	}
	// the C++ AdsHandle destructor deletes the handle at scope end
	defer device.DeleteHandle(handle)

	if !hasValue {
		return varRead(device, handle, uint32(size))
	}

	logVerbose("name>" + name + "< value>" + value + "<\n")
	logVerbose("size>" + strconv.FormatUint(size, 10) +
		"< value>" + value + "<\n")
	return varWrite(device, handle, value, size)
}

// varRead ports the RunVar read mode: read by handle, then print
// per the bytesRead size class (PrintAs dispatch).
func varRead(device *client.Client, handle uint32, size uint32) int {
	data, err := device.Read(ads.IGrpSymValByHnd, handle, size)
	if err != nil {
		status := requestErr(err)
		failWithHex("RunVar", status)
		return int(status)
	}
	switch len(data) {
	case 1:
		fmt.Println(uint64(data[0]))
	case 2:
		fmt.Println(uint64(binary.LittleEndian.Uint16(data)))
	case 4:
		fmt.Println(uint64(binary.LittleEndian.Uint32(data)))
	case 8:
		fmt.Println(binary.LittleEndian.Uint64(data))
	default:
		os.Stdout.Write(data)
	}
	return 0 // !std::cout.good() is always false in Go
}

// varWrite ports the RunVar write mode dispatch. Numeric sizes go
// through StringTo saturation; STRING is strncpy into 255 bytes.
// Write failures return the status with NO log (C++ parity).
func varWrite(device *client.Client, handle uint32, value string,
	size uint64) int {
	var b [8]byte
	switch size {
	case 1, 2, 4, 8:
		bits := int(size * 8)
		if size == 1 {
			// StringTo<uint8_t> = static_cast<uint8_t>(StringTo<u32>)
			bits = 32
		}
		v := stringToUint(value, 0, bits)
		binary.LittleEndian.PutUint64(b[:], v)
		err := device.Write(ads.IGrpSymValByHnd, handle, b[:size])
		if err != nil {
			return int(requestErr(err))
		}
		return 0
	default: // STRING: strncpy(writeBuffer, value, 255)
		buf := make([]byte, size)
		copy(buf, value) // truncates; NUL-fills the remainder
		err := device.Write(ads.IGrpSymValByHnd, handle, buf)
		if err != nil {
			return int(requestErr(err))
		}
		return 0
	}
}
