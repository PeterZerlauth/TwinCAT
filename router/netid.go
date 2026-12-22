package router

import (
	"errors"
	"fmt"
	"net"

	"github.com/PeterZerlauth/Beckhoff/ads"
)

// deriveNetId returns the NetId the TwinCAT convention derives from the
// host when none was configured: the four bytes of the first non-loopback
// IPv4 address followed by .1.1 (AmsNetId.cpp:10-18; "in case no local
// AmsNetId was set previously, we derive one", AmsRouter.cpp:102-105).
// It fails when the host has no suitable address — callers surface that
// as a Start error rather than serving a silent zero NetId.
func deriveNetId() (ads.NetId, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ads.NetId{}, fmt.Errorf("router: derive NetId: %w", err)
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if ip := ipNet.IP.To4(); ip != nil {
				return netIdFromIPv4(ip), nil
			}
		}
	}
	return ads.NetId{}, errors.New(
		"router: no non-loopback IPv4 address to derive a NetId from; " +
			"use NewRouterWithNetId with an explicit identity")
}

// netIdFromIPv4 maps an IPv4 address to its TwinCAT NetId: the four IP
// bytes followed by 1.1 (AmsNetId.cpp:10-18) — e.g.
// 192.168.100.10 → "192.168.100.10.1.1".
func netIdFromIPv4(ip net.IP) ads.NetId {
	return ads.NetId{ip[0], ip[1], ip[2], ip[3], 1, 1}
}
