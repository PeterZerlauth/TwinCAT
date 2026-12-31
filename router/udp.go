package router

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
)

// AMS UDP service constants shared by the discovery
// and ADDROUTE services (AdsLib.cpp SendRecv).
const (
	udpCookie      = 0x71146603 // packet magic
	udpSvcResponse = 0x80000000 // response flag
	udpHeaderLen   = 12         // cookie+invokeId+service
	udpAmsAddrLen  = 8          // netId(6) + port(2)
)

// EnableUDP turns on the UDP services listener
// (broadcast discovery + ADDROUTE); call before Start.
func (r *Router) EnableUDP(addr string) { r.udpAddr = addr }

// UDPListenAddress returns the configured UDP listen
// address; empty when unset (EnableUDP or config).
func (r *Router) UDPListenAddress() string { return r.udpAddr }

// UDPAddress returns the UDP listener's bound address;
// empty when disabled or before Start.
func (r *Router) UDPAddress() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.udpLn == nil {
		return ""
	}
	return r.udpLn.LocalAddr().String()
}

// startUDPService opens the UDP listener when one was
// configured (EnableUDP or config UdpPort); the
// DisableAdsDiscovery config toggle overrides both.
func (r *Router) startUDPService() error {
	if r.udpAddr == "" || r.disableDiscovery {
		return nil
	}
	ln, err := net.ListenPacket("udp", r.udpAddr)
	if err != nil {
		return fmt.Errorf("udp listen: %w", err)
	}
	r.mu.Lock()
	if r.udpLn != nil {
		r.mu.Unlock()
		_ = ln.Close()
		return nil // already serving
	}
	r.udpLn = ln
	r.mu.Unlock()
	r.log.Info("udp discovery/addroute", "addr", r.udpAddr)

	go r.udpServiceLoop(ln)
	return nil
}

// udpServiceLoop serves UDP datagrams until the
// listener closes. Each datagram gets its own
// goroutine: ADDROUTE may dial a slow gateway.
func (r *Router) udpServiceLoop(ln net.PacketConn) {
	buf := make([]byte, 2048)
	for {
		n, from, err := ln.ReadFrom(buf)
		if err != nil {
			return // listener closed: clean exit
		}
		req := make([]byte, n)
		copy(req, buf[:n])
		go r.handleUDP(ln, req, from)
	}
}

// handleUDP dispatches one datagram by service id.
// Malformed datagrams are dropped: a 0-byte datagram
// once crashed TwinCAT's discovery service (advisory
// 2019-004), so nothing here may panic.
func (r *Router) handleUDP(ln net.PacketConn, req []byte, from net.Addr) {
	svc, ok := udpServiceID(req)
	if !ok {
		if r.log.Enabled() {
			r.log.Logf("udp: drop packet from %v: bad header len=%d head=%s",
				from, len(req), udpHeadHex(req))
		}
		return
	}
	switch svc {
	case udpSvcDiscovery:
		r.handleDiscovery(ln, req, from)
	case udpSvcAddRoute:
		r.handleAddRoute(ln, req, from)
	default:
		if r.log.Enabled() {
			r.log.Logf("udp: drop packet from %v: service %d", from, svc)
		}
	}
}

// udpServiceID checks the cookie and returns the
// datagram's service id; ok=false when malformed.
func udpServiceID(b []byte) (uint32, bool) {
	if len(b) < udpHeaderLen {
		return 0, false
	}
	if binary.LittleEndian.Uint32(b[0:4]) != udpCookie {
		return 0, false
	}
	return binary.LittleEndian.Uint32(b[8:12]), true
}

// udpHeadHex formats the leading bytes of a dropped
// datagram as hex, for wire-format diagnostics.
func udpHeadHex(b []byte) string {
	const head = 24 // the full discovery header
	if len(b) > head {
		b = b[:head]
	}
	return hex.EncodeToString(b)
}
