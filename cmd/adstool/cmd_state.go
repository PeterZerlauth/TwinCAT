// adstool: Go port of the C++ AdsTool CLI.
package main

// cmd_state.go — port of RunState (main.cpp).

import (
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// adsStateMaxStates is ADSSTATE::ADSSTATE_MAXSTATES.
const adsStateMaxStates = 20

// containsInt reports whether v is in the sorted-unique list.
func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// runState ports RunState: read the target state, optionally
// compare against a state list or set the smallest one.
// Default port 10000 (system service).
func runState(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	params := newParameterList(
		parameterOption{key: "--compare", isFlag: true})
	args.parse(params)

	var stateList []int
	for {
		value, ok := args.popCString("")
		if !ok {
			break
		}
		n, ok := stdStoi(value)
		if !ok {
			// std::stoi throws invalid_argument/out_of_range("stoi")
			panic(exErr("stoi"))
		}
		if !containsInt(stateList, n) {
			stateList = append(stateList, n)
			sort.Ints(stateList)
		}
		if n >= adsStateMaxStates {
			usage("Requested state '" + strconv.Itoa(n) +
				"' exceeds max (" +
				strconv.Itoa(adsStateMaxStates) + ")\n")
		}
	}

	device := newClient(gw, netId, portOr(port, 10000))
	defer device.Close()

	state, err := device.ReadState()
	if err != nil {
		opErr(err)
	}
	// C++ GetState rejects states >= ADSSTATE_MAXSTATES
	for _, s := range []uint16{state.AdsState, state.DevState} {
		if s >= adsStateMaxStates {
			panic(exErr("Unknown ADSSTATE(" +
				strconv.FormatUint(uint64(s), 10) + ")"))
		}
	}

	if params.getBool("--compare") {
		if len(stateList) == 0 {
			usage("--compare requires at least one state")
		}
		// C++ returns find()==end(): 0 when the state matches
		if containsInt(stateList, int(state.AdsState)) {
			return 0
		}
		return 1
	}

	if len(stateList) > 0 {
		err := device.WriteControl(uint16(stateList[0]),
			state.DevState, nil)
		if err != nil {
			var ae *ads.Error
			// After a RUN/CONFIG change the target might not
			// answer (1861) or close the connection (26)
			if errors.As(err, &ae) &&
				(ae.Code == 1861 || ae.Code == 26) {
				// ignore both
			} else {
				opErr(err)
			}
		}
	} else {
		fmt.Println(int(state.AdsState))
	}
	return 0
}
