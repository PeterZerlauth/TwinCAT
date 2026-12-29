package router

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// AMS UDP ADDROUTE constants, per the AdsLib
// reference (AdsLib.cpp: SendRecv, AddRemoteRoute).
const (
	udpCookie      = 0x71146603 // packet magic
	udpSvcAddRoute = 6          // UdpServiceId::ADDROUTE
	udpSvcResponse = 0x80000000 // response flag
	udpHeaderLen   = 12         // cookie+invokeId+service
	udpAmsAddrLen  = 8          // netId(6) + port(2)
)

// UDP tag ids (AdsLib.cpp UdpTag enum).
const (
	udpTagError     = 1  // reply: u32 error code
	udpTagPassword  = 2  // never logged
	udpTagComputer  = 5  // carries the route's IP address
	udpTagNetId     = 7  // 6 raw bytes, no NUL
	udpTagRouteName = 12 // route label (log only)
	udpTagUserName  = 13 // log only
)

// udpErrRejected mirrors the genuine router's reject
// tag: the real notebook answers addroute with 4.
const udpErrRejected uint32 = 4

// addRouteReq is a parsed ADDROUTE request.
type addRouteReq struct {
	ams   [udpAmsAddrLen]byte // echoed into the reply
	netId ads.NetId           // route to install (NETID tag)
	addr  string              // gateway address (COMPUTERNAME tag)
	user  string              // USERNAME tag, log only
	route string              // ROUTENAME tag, log only
}

// EnableUDPAddRoute turns on the UDP ADDROUTE
// listener; call it before Start.
func (r *Router) EnableUDPAddRoute(addr string) { r.udpAddr = addr }

// UDPAddRouteAddr returns the ADDROUTE listener's
// address; empty when disabled or before Start.
func (r *Router) UDPAddRouteAddr() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.udpLn == nil {
		return ""
	}
	return r.udpLn.LocalAddr().String()
}

// startUDPAddRoute opens the UDP ADDROUTE listener
// when one was configured.
func (r *Router) startUDPAddRoute() error {
	if r.udpAddr == "" {
		return nil
	}
	ln, err := net.ListenPacket("udp", r.udpAddr)
	if err != nil {
		return fmt.Errorf("udp addroute: %w", err)
	}
	r.mu.Lock()
	if r.udpLn != nil {
		r.mu.Unlock()
		_ = ln.Close()
		return nil // already serving
	}
	r.udpLn = ln
	r.mu.Unlock()

	go r.udpAddRouteLoop(ln)
	return nil
}

// udpAddRouteLoop serves ADDROUTE datagrams until the
// listener closes.
func (r *Router) udpAddRouteLoop(ln net.PacketConn) {
	buf := make([]byte, 2048)
	for {
		n, from, err := ln.ReadFrom(buf)
		if err != nil {
			return // listener closed: clean exit
		}
		req := make([]byte, n)
		copy(req, buf[:n])
		go r.handleAddRoute(ln, req, from)
	}
}

// handleAddRoute answers one ADDROUTE datagram. The
// reply carries a u32 error tag; 0 means success.
func (r *Router) handleAddRoute(ln net.PacketConn, req []byte, from net.Addr) {
	q, err := parseAddRoute(req)
	if err != nil {
		if r.log.Enabled() {
			r.log.Logf("addroute: drop packet from %v: %v", from, err)
		}
		return
	}
	if r.log.Enabled() {
		r.log.Logf("addroute: req netid=%s addr=%s user=%s route=%s",
			q.netId, q.addr, q.user, q.route)
	}
	code := r.applyAddRoute(q)
	if r.log.Enabled() {
		r.log.Logf("addroute: reply netid=%s code=%d", q.netId, code)
	}
	resp := buildAddRouteResponse(q.ams, code)
	if _, err := ln.WriteTo(resp, from); err != nil && r.log.Enabled() {
		r.log.Logf("addroute: reply to %v failed: %v", from, err)
	}
}

// applyAddRoute installs the route and returns the
// reply's error code.
func (r *Router) applyAddRoute(q addRouteReq) uint32 {
	gw := normalizeGateway(q.addr, DefaultTcpPort)
	if old, ok := r.routeGateway(q.netId); ok && old != gw {
		if r.log.Enabled() {
			r.log.Logf("addroute: reject netid=%s: exists via %s", q.netId, old)
		}
		return udpErrRejected
	}
	if err := r.AddRoute(q.netId, gw); err != nil {
		// AddRoute errors on conflicts (route unchanged)
		// and on dial failure (route kept). Tell apart.
		if cur, ok := r.routeGateway(q.netId); !ok || cur != gw {
			return udpErrRejected
		}
		// Dial failure is not fatal: the route stays
		// registered, so the reply stays 0.
		if r.log.Enabled() {
			r.log.Logf("addroute: netid=%s kept, dial failed: %v", q.netId, err)
		}
	}
	return 0
}

// routeGateway returns the gateway an existing route
// to netId uses; ok=false when no route exists.
func (r *Router) routeGateway(netId ads.NetId) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rt, ok := r.routes[netId]
	if !ok {
		return "", false
	}
	return rt.gateway, true
}

// parseAddRoute decodes one ADDROUTE datagram. Tags
// are parsed in any order; strings carry a NUL.
func parseAddRoute(b []byte) (addRouteReq, error) {
	var q addRouteReq
	if len(b) < udpHeaderLen+udpAmsAddrLen+4 {
		return q, errors.New("short datagram")
	}
	if binary.LittleEndian.Uint32(b[0:4]) != udpCookie {
		return q, errors.New("bad cookie")
	}
	if binary.LittleEndian.Uint32(b[8:12]) != udpSvcAddRoute {
		return q, errors.New("not an ADDROUTE service")
	}
	copy(q.ams[:], b[udpHeaderLen:udpHeaderLen+udpAmsAddrLen])
	pos := udpHeaderLen + udpAmsAddrLen
	count := binary.LittleEndian.Uint32(b[pos : pos+4])
	pos += 4
	if uint64(count)*4 > uint64(len(b)-pos) {
		return q, errors.New("tag count overflows datagram")
	}
	for i := uint32(0); i < count; i++ {
		if pos+4 > len(b) {
			return q, errors.New("truncated tag header")
		}
		id := binary.LittleEndian.Uint16(b[pos : pos+2])
		size := int(binary.LittleEndian.Uint16(b[pos+2 : pos+4]))
		pos += 4
		if size > len(b)-pos {
			return q, errors.New("truncated tag data")
		}
		data := b[pos : pos+size]
		pos += size
		var err error
		if q, err = parseAddRouteTag(q, id, data); err != nil {
			return q, err
		}
	}
	if q.netId == (ads.NetId{}) {
		return q, errors.New("missing NETID tag")
	}
	if q.addr == "" {
		return q, errors.New("missing COMPUTERNAME tag")
	}
	return q, nil
}

// parseAddRouteTag folds one tag into the request.
// PASSWORD and unknown tags are ignored.
func parseAddRouteTag(q addRouteReq, id uint16, data []byte) (addRouteReq, error) {
	switch id {
	case udpTagNetId:
		if len(data) != 6 {
			return q, errors.New("bad NETID tag size")
		}
		copy(q.netId[:], data)
	case udpTagComputer:
		q.addr = udpTagString(data)
	case udpTagUserName:
		q.user = udpTagString(data)
	case udpTagRouteName:
		q.route = udpTagString(data)
	}
	return q, nil
}

// udpTagString strips a string tag's NUL terminator.
func udpTagString(data []byte) string {
	if len(data) > 0 && data[len(data)-1] == 0 {
		data = data[:len(data)-1]
	}
	return string(data)
}

// buildAddRouteResponse encodes the ADDROUTE reply:
// header, AmsAddr echo, then one u32 error tag.
func buildAddRouteResponse(ams [udpAmsAddrLen]byte, code uint32) []byte {
	b := make([]byte, udpHeaderLen+udpAmsAddrLen+12)
	binary.LittleEndian.PutUint32(b[0:4], udpCookie)
	binary.LittleEndian.PutUint32(b[4:8], 0) // invokeId is always 0
	binary.LittleEndian.PutUint32(b[8:12], udpSvcAddRoute|udpSvcResponse)
	copy(b[udpHeaderLen:udpHeaderLen+udpAmsAddrLen], ams[:])
	p := udpHeaderLen + udpAmsAddrLen
	binary.LittleEndian.PutUint32(b[p:p+4], 1) // one tag follows
	binary.LittleEndian.PutUint16(b[p+4:p+6], udpTagError)
	binary.LittleEndian.PutUint16(b[p+6:p+8], 4) // tag data length
	binary.LittleEndian.PutUint32(b[p+8:p+12], code)
	return b
}
