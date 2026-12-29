// adstool: Go port of the C++ AdsTool CLI.
package main

// connect.go — AdsDevice construction and error-code mapping.

import (
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
)

// gatewayConfig ports the plain fields of bhf::ads::GatewayConfig.
type gatewayConfig struct {
	gateway     string
	connectTmms uint32
}

// portOr ports "port ? port : def".
func portOr(port, def uint16) uint16 {
	if port != 0 {
		return port
	}
	return def
}

// newClient ports the AdsDevice member-init: dial the router
// gateway, then bind the target netId and port.
func newClient(gw gatewayConfig, netId ads.NetId, port uint16) *client.Client {
	c := dialRouter(gw)
	if err := c.Connect(netId.String(), port); err != nil {
		c.Close()
		opErr(err)
	}
	return c
}

// dialRouter ports the AddLocalRoute socket setup: an empty
// host fails like getaddrinfo("") does, before any dial.
func dialRouter(gw gatewayConfig) *client.Client {
	host := hostPart(gw.gateway)
	if host == "" {
		logError("AddLocalRoute(): Invalid or unknown host: " + host)
		panic(adsErr{6})
	}
	c, err := client.Dial(gw.gateway)
	if err != nil {
		panic(dialErr(gw.gateway, err))
	}
	return c
}

// hostPart ports ParseHostAndPort's host extraction: the part
// of "host[:port]" that getaddrinfo sees (brackets stripped).
func hostPart(hostPort string) string {
	if hostPort == "" {
		return ""
	}
	host := hostPort
	split := strings.LastIndex(host, ":")
	if strings.Index(host, ":") != split {
		// more than one colon -> IPv6
		if strings.LastIndex(host, "]") > split {
			split = -1 // IPv6 without port
		}
	}
	if split >= 0 {
		host = host[:split]
	}
	if len(host) > 0 && host[len(host)-1] == ']' {
		host = host[:len(host)-1]
	}
	if len(host) > 0 && host[0] == '[' {
		host = host[1:]
	}
	return host
}

// dialErr maps a router dial failure into the AddLocalRoute
// exception model, logging like the C++ Socket class does.
func dialErr(host string, err error) adsErr {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		logError("AddLocalRoute(): Invalid or unknown host: " +
			hostPart(host))
		return adsErr{6}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		// C++ logs the connect timeout, then throws TimeoutEx
		logWarn("Socket(): connect failed")
		logError("Socket(): connect timed out")
		return adsErr{1861}
	}
	// C++ warns once per resolved address; Go dials once
	logWarn("Socket(): connect failed")
	logError("Unable to create socket")
	logError("AddLocalRoute(): " + errnoMessage(err))
	return adsErr{6}
}

// errnoMessage renders a dial failure like C++ strerror():
// capitalized, e.g. "connection refused" -> "Connection refused".
func errnoMessage(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		s := errno.Error()
		if s != "" {
			return strings.ToUpper(s[:1]) + s[1:]
		}
	}
	return err.Error()
}

// opErr converts a client error into a panic: an *ads.Error
// becomes its AdsException equivalent, anything else a
// runtime_error-style exErr (exit -2).
func opErr(err error) {
	var ae *ads.Error
	if errors.As(err, &ae) {
		panic(adsErr{int64(ae.Code)})
	}
	panic(exErr(err.Error()))
}

// requestErr extracts the ADS status code from a failed request.
// Non-ADS errors (transport failures) become exErr (exit -2);
// C++ would return a status code there (documented gap).
func requestErr(err error) int64 {
	var ae *ads.Error
	if errors.As(err, &ae) {
		return int64(ae.Code)
	}
	panic(exErr(err.Error()))
}

// failWithHex ports the "RunX(): failed with: 0x<hex>" error log
// (std::hex, lowercase, no padding).
func failWithHex(fn string, status int64) {
	logError(fn + "(): failed with: 0x" +
		strconv.FormatUint(uint64(status), 16) + "\n")
}

// isStdinTTY approximates isatty(fileno(stdin)) for RunRaw: a
// character device is treated as a terminal (no stdin read).
func isStdinTTY() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
