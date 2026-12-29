// adstool: Go port of the C++ AdsTool CLI.
package main

// cmd_sysserv.go — port of SysServAccess (SysServAccess.cpp).

import (
	"encoding/binary"
	"errors"
	"strconv"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// ADSSTATE values used by the reconfig flow.
const (
	adsStateConfig      = 15
	adsStateReconfig    = 16
	adsErrDeviceTimeout = 1817
)

// sysServState ports AdsSysServState: 16 packed little-endian
// bytes exactly as sent by the system service.
type sysServState struct {
	leAdsState     uint16
	leDeviceState  uint16
	leRestartIndex uint16
	version        uint8
	revision       uint8
	leBuild        uint16
	platform       uint8
	osType         uint8
	leFlags        uint16
	reserved       uint16
}

// parseSysServState decodes the 16-byte wire form.
func parseSysServState(b []byte) sysServState {
	return sysServState{
		leAdsState:     binary.LittleEndian.Uint16(b[0:]),
		leDeviceState:  binary.LittleEndian.Uint16(b[2:]),
		leRestartIndex: binary.LittleEndian.Uint16(b[4:]),
		version:        b[6],
		revision:       b[7],
		leBuild:        binary.LittleEndian.Uint16(b[8:]),
		platform:       b[10],
		osType:         b[11],
		leFlags:        binary.LittleEndian.Uint16(b[12:]),
		reserved:       binary.LittleEndian.Uint16(b[14:]),
	}
}

// restartCounter ports AdsSysServState::restartCounter: bits 8..11
// of the little-endian flags field.
func (s sysServState) restartCounter() uint8 {
	return uint8(s.leFlags>>8) & 0xF
}

// toState ports AdsSysServState::toState: validates a wire state
// against ADSSTATE_MAXSTATES (a bad one is an uncaught throw).
func toState(le uint16) uint16 {
	if le >= adsStateMaxStates {
		panic(exErr("Unknown ADSSTATE(" +
			strconv.FormatUint(uint64(le), 10) + ")"))
	}
	return le
}

// readSysServState ports the static ReadSysServState helper. The
// duplicated function name in the log is a C++ quirk (parity).
func readSysServState(device *client.Client) (sysServState, int64) {
	data, err := device.Read(ads.IGrpSysServState, 0, 16)
	if err != nil {
		return sysServState{}, requestErr(err)
	}
	if len(data) != 16 {
		logError("ReadSysServState(): ReadSysServState() read " +
			strconv.Itoa(len(data)) + " bytes, expected 16\n")
		return sysServState{}, 1798
	}
	return parseSysServState(data), 0
}

// runSysServ ports RunSysServ (main.cpp). Default port 10000.
func runSysServ(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	command, _ := args.popCString(
		"sysserv command is missing (reconfig)")
	device := newClient(gw, netId, portOr(port, 10000))
	defer device.Close()

	if command == "reconfig" {
		params := newParameterList(parameterOption{key: "--timeout"})
		args.parse(params)
		timeout := uint32(params.getUint("--timeout", 30, 32))
		return reconfig(device, timeout)
	}
	logError("RunSysServ(): Unknown sysserv command '" +
		command + "'\n")
	return -1
}

// reconfig ports SysServAccess::Reconfig: trigger RECONFIG, then
// poll until the restart counter changed and the device is CONFIG.
func reconfig(device *client.Client, timeout uint32) int {
	oldState, status := readSysServState(device)
	if status != 0 {
		return int(status)
	}

	// Trigger RECONFIG. toState may throw (uncaught, as in C++);
	// AdsException 1861/26 after the mode change is ignored.
	err := device.WriteControl(adsStateReconfig,
		toState(oldState.leDeviceState), nil)
	if err != nil {
		var ae *ads.Error
		if errors.As(err, &ae) &&
			(ae.Code == 1861 || ae.Code == 26) {
			// ignore both
		} else {
			opErr(err)
		}
	}

	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	counterChanged := false
	for time.Now().Before(deadline) {
		newState, st := readSysServState(device)
		if st == 0 {
			if !counterChanged && newState.restartCounter() !=
				oldState.restartCounter() {
				counterChanged = true
			}
			if counterChanged &&
				toState(newState.leAdsState) == adsStateConfig {
				return 0
			}
		}
		time.Sleep(time.Second)
	}
	return adsErrDeviceTimeout
}
