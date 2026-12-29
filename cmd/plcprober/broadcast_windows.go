//go:build windows

package main

import (
	"net"
	"syscall"
)

// enableBroadcast sets SO_BROADCAST so the socket can
// send datagrams to broadcast addresses.
func enableBroadcast(c net.PacketConn) {
	uc, ok := c.(*net.UDPConn)
	if !ok {
		return
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		_ = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
	})
}
