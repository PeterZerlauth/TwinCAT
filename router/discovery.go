package router

import (
	"encoding/binary"
	"errors"
	"net"
	"os"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Broadcast discovery: service 1 answers searches on
// UDP 48899 (AdsLib.cpp calls it SERVERINFO).
const udpSvcDiscovery = 1

// Discovery response block ids (plc4x ads-discovery
// spec). HOST_NAME reuses udpTagComputer (id 5).
const (
	udpTagVersion     = 3  // 4 bytes: major, minor, patch LE16
	udpTagOsData      = 4  // free-form OS description
	udpTagFingerprint = 18 // TLS cert SHA-256 hex (Secure ADS)
)

// routerVersion is reported in discovery responses;
// keep in sync with the VERSION file.
const routerVersion = "0.5.0"

// routerVersionBlock encodes routerVersion for the
// VERSION tag: major, minor, patch as LE16.
var routerVersionBlock = [4]byte{0, 5, 0, 0}

// handleDiscovery answers one broadcast discovery
// datagram with host, OS and version blocks.
func (r *Router) handleDiscovery(ln net.PacketConn, req []byte, from net.Addr) {
	reqId, err := parseDiscovery(req)
	if err != nil {
		if r.log.Enabled() {
			r.log.Logf("discovery: drop packet from %v: %v", from, err)
		}
		return
	}
	resp := buildDiscoveryResponse(r.NetId(), reqId, discoveryHost(), discoveryOsData(), r.tlsFingerprint)
	if r.log.Enabled() {
		r.log.Logf("discovery: reply to %v as netid=%s", from, r.NetId())
	}
	if _, err := ln.WriteTo(resp, from); err != nil && r.log.Enabled() {
		r.log.Logf("discovery: reply to %v failed: %v", from, err)
	}
}

// parseDiscovery decodes a discovery request and
// returns the id to echo into the response.
func parseDiscovery(b []byte) (uint32, error) {
	if len(b) < udpHeaderLen+udpAmsAddrLen+4 {
		return 0, errors.New("short datagram")
	}
	if binary.LittleEndian.Uint32(b[0:4]) != udpCookie {
		return 0, errors.New("bad cookie")
	}
	if binary.LittleEndian.Uint32(b[8:12]) != udpSvcDiscovery {
		return 0, errors.New("not a discovery service")
	}
	return binary.LittleEndian.Uint32(b[4:8]), nil
}

// buildDiscoveryResponse encodes the reply: a 24-byte
// header, then HOST_NAME, OS_DATA, VERSION and, when the
// router serves Secure ADS, the TLS cert FINGERPRINT.
func buildDiscoveryResponse(netId ads.NetId, reqId uint32, host, osData, fingerprint string) []byte {
	b := make([]byte, 0, 64+len(host)+len(osData)+len(fingerprint))
	u32 := func(v uint32) {
		var t [4]byte
		binary.LittleEndian.PutUint32(t[:], v)
		b = append(b, t[:]...)
	}
	u16 := func(v uint16) {
		var t [2]byte
		binary.LittleEndian.PutUint16(t[:], v)
		b = append(b, t[:]...)
	}
	appendNul := func(s string) []byte { return append([]byte(s), 0) }
	tag := func(id uint16, data []byte) {
		u16(id)
		u16(uint16(len(data)))
		b = append(b, data...)
	}

	tagCount := uint32(3)
	if fingerprint != "" {
		tagCount = 4
	}
	u32(udpCookie)
	u32(reqId) // echo the request id
	u32(udpSvcDiscovery | udpSvcResponse)
	b = append(b, netId[:]...)
	u16(udpSystemPort) // AMS SYSTEM_SERVICE
	u32(tagCount)      // blocks follow

	tag(udpTagComputer, appendNul(host))
	tag(udpTagOsData, []byte(osData))
	tag(udpTagVersion, routerVersionBlock[:])
	if fingerprint != "" {
		tag(udpTagFingerprint, []byte(fingerprint))
	}
	return b
}

// discoveryHost is the response HOST_NAME block; it
// falls back to a product name when unset.
func discoveryHost() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "twincat-go-router"
	}
	return h
}

// udpSystemPort is the AMS SYSTEM_SERVICE port; real
// TwinCAT routers answer discovery from it.
const udpSystemPort = 10000
