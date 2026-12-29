// adstool: Go port of the C++ AdsTool CLI.
package main

// main.go — entry point, exception model, retry wrapper, dispatch.

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// adsErr ports AdsException: an ADS error code with the C++ what().
type adsErr struct{ code int64 }

func (e adsErr) Error() string {
	return "Ads operation failed with error code " +
		strconv.FormatInt(e.code, 10) + "."
}

// exErr ports std::runtime_error / out_of_range / invalid_argument.
type exErr string

func (e exErr) Error() string { return string(e) }

// unkErr ports a C++ "throw <int>": only catch(...) sees it.
type unkErr struct{}

func (e unkErr) Error() string { return "unknown exception" }

// tryRun ports TryRun: maps panics onto the C++ exit codes.
func tryRun(f func() int) (result int) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		switch e := r.(type) {
		case adsErr:
			logError("AdsException message: " + e.Error() + "\n")
			result = int(e.code)
		case exErr:
			logError("Exception: " + string(e) + "\n")
			result = -2
		default:
			logError("Unknown exception\n")
			result = -1
		}
	}()
	return f()
}

// run ports Run: a non-zero result retries up to "retries" times
// with a 1s pause, then gives up.
func run(f func() int, retries uint64) int {
	result := tryRun(f)
	if result == 0 || retries == 0 {
		return result
	}
	for retries > 0 {
		retries--
		logWarn("Command failed, retrying...\n")
		time.Sleep(time.Second)
		result = tryRun(f)
		if result == 0 {
			return 0
		}
	}
	logError("Too many retries, giving up!\n")
	return result
}

// parseCommand ports ParseCommand: target parsing, global options,
// gateway setup and the command dispatch.
func parseCommand(argv []string) int {
	args := &commandline{argv: argv}
	args.popCString("") // drop argv[0] program name
	str, _ := args.popCString("Target is missing")
	if str == "--help" {
		usage("")
	} else if str == "--version" {
		return version()
	}
	// strcspn: no ':' yields strlen, so the port string is empty
	split := strings.IndexByte(str, ':')
	if split < 0 {
		split = len(str)
	}
	netId := str[:split]
	port := uint16(tryStoi16(str[split:]))
	logVerbose("NetId>" + netId + "< port>" +
		strconv.FormatUint(uint64(port), 10) + "<\n")

	global := newParameterList(
		parameterOption{key: "--connect-timeout"},
		parameterOption{key: "--gw"},
		parameterOption{key: "--localams"},
		parameterOption{key: "--log-level"},
		parameterOption{key: "--retry"},
		parameterOption{key: "--tls-ca"},
		parameterOption{key: "--tls-cert"},
		parameterOption{key: "--tls-credentials"},
		parameterOption{key: "--tls-fingerprint"},
		parameterOption{key: "--tls-gw"},
	)
	args.parse(global)

	gw := parseGateway(global)
	retries := global.getUint("--retry", 0, 64)
	// C++ calls SetLocalAddress(make_AmsNetId(--localams)); the Go
	// client derives its own source NetId, so this is accepted and
	// ignored (documented gap).
	global.getString("--localams")

	ll := global.getUint("--log-level", 1, 64)
	logLevel = int(min(ll, 4))

	cmd, _ := args.popCString("Command is missing")
	switch cmd {
	case "addroute":
		return run(func() int { return runAddRoute(netId, args) }, retries)
	case "fingerprint":
		return run(func() int { return runFingerprint(netId) }, retries)
	case "netid":
		return run(func() int { return runNetId(netId) }, retries)
	}

	commands := map[string]func(ads.NetId, uint16, gatewayConfig,
		*commandline) int{
		"dc-diag":      runDCDiag,
		"ecat":         runECat,
		"file":         runFile,
		"registry":     runRegistry,
		"license":      runLicense,
		"pciscan":      runPCIScan,
		"plc":          runPLC,
		"raw":          runRaw,
		"rtime":        runRTime,
		"startprocess": runStartProcess,
		"state":        runState,
		"sysserv":      runSysServ,
		"var":          runVar,
	}
	if f, ok := commands[cmd]; ok {
		return run(func() int {
			return f(makeAmsNetId(netId), port, gw, args)
		}, retries)
	}
	usage("Unknown command >" + cmd + "<\n")
	return 0
}

func main() {
	os.Exit(tryRun(func() int { return parseCommand(os.Args) }))
}
