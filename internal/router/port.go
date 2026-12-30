package router

import (
	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// portKind distinguishes client ports from server ports.
type portKind int

const (
	kindClient portKind = iota
	kindServer
)

// FrameHandler serves frames for a server port.
// The returned header is the response header.
type FrameHandler interface {
	HandleFrame(src ads.Addr, hdr ads.Header, payload []byte) (ads.Header, []byte, error)
}

// portEntry binds one AMS port to a live connection.
type portEntry struct {
	netId   ads.NetId    // owner's NetId (always the router's NetId)
	kind    portKind     // client (allocated) or server (registered)
	conn    *amsConn     // inbound connection this port is served on
	handler FrameHandler // in-process server handler (nil when out-of-process)
}

// allocatePort scans the pool for the first free slot.
// Caller must hold r.mu.
func (r *Router) allocatePort() (uint16, error) {
	for port := uint16(ads.PortBase); port < uint16(ads.PortBase+ads.NumPortsMax); port++ {
		if _, taken := r.ports[port]; !taken {
			return port, nil
		}
	}
	return 0, ads.ErrNoMoreQueues // port pool exhausted (0x0508)
}

// releasePort frees a port. The caller must hold r.mu.
func (r *Router) releasePort(port uint16) {
	delete(r.ports, port)
}

// portOf returns the entry for a port, or nil.
// Caller must hold r.mu.
func (r *Router) portOf(port uint16) *portEntry {
	return r.ports[port]
}

// ownsServerPort reports whether conn owns a server port.
// Server conns keep pool ports; caller must hold r.mu.
func (r *Router) ownsServerPort(conn *amsConn) bool {
	for _, p := range r.ports {
		if p.conn == conn && p.kind == kindServer {
			return true
		}
	}
	return false
}

// bindPort registers port on conn. Caller must hold r.mu.
// Server ports must be free and outside the client pool.
func (r *Router) bindPort(port uint16, kind portKind, conn *amsConn, h FrameHandler) error {
	if _, taken := r.ports[port]; taken {
		return ads.ErrPortAlreadyInUse // 0x0506
	}
	if kind == kindServer && inClientPool(port) {
		return ads.ErrPortAlreadyInUse // client pool is router-allocated only
	}
	r.ports[port] = &portEntry{
		netId:   r.netId,
		kind:    kind,
		conn:    conn,
		handler: h,
	}
	return nil
}

// ensureClientPort returns conn's client port, allocating
// one if needed. Caller must hold r.mu.
func (r *Router) ensureClientPort(conn *amsConn) (uint16, error) {
	if conn.port != 0 {
		return conn.port, nil
	}
	port, err := r.allocatePort()
	if err != nil {
		return 0, err
	}
	if err := r.bindPort(port, kindClient, conn, nil); err != nil {
		return 0, err
	}
	conn.port = port
	return port, nil
}

// inClientPool reports whether port is in the pool.
func inClientPool(port uint16) bool {
	return port >= uint16(ads.PortBase) && port < uint16(ads.PortBase+ads.NumPortsMax)
}

// releaseConnPorts releases every port bound to conn.
// Caller must hold r.mu.
func (r *Router) releaseConnPorts(conn *amsConn) {
	for port, p := range r.ports {
		if p.conn == conn {
			delete(r.ports, port)
		}
	}
}
