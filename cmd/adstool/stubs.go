// adstool: Go port of the C++ AdsTool CLI.
package main

// stubs.go — placeholders for commands still being ported. Each
// panics with a runtime_error-style exErr (exit -2) until its
// port lands.

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// runAddRoute ports RunAddRoute: takes the RAW netId string.
func runAddRoute(netId string, args *commandline) int {
	panic(exErr("stub: runAddRoute"))
}

// runFingerprint ports RunFingerprint: takes the RAW netId string.
func runFingerprint(netId string) int {
	panic(exErr("stub: runFingerprint"))
}

// runNetId ports RunNetId: takes the RAW netId string.
func runNetId(netId string) int {
	panic(exErr("stub: runNetId"))
}

func runDCDiag(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	panic(exErr("stub: runDCDiag"))
}

func runECat(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	panic(exErr("stub: runECat"))
}

func runFile(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	panic(exErr("stub: runFile"))
}

func runRegistry(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	panic(exErr("stub: runRegistry"))
}

func runLicense(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	panic(exErr("stub: runLicense"))
}

func runPCIScan(netId ads.NetId, port uint16, gw gatewayConfig,
	args *commandline) int {
	panic(exErr("stub: runPCIScan"))
}
