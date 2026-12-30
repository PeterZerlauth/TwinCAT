package router

import (
	"errors"
	"fmt"
	"net"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// deriveNetId derives a NetId from the host IPv4 address,
// followed by .1.1 (TwinCAT convention).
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

// netIdFromIPv4 maps an IPv4 address to its NetId.
func netIdFromIPv4(ip net.IP) ads.NetId {
	return ads.NetId{ip[0], ip[1], ip[2], ip[3], 1, 1}
}
