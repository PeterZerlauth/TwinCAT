package router

import (
	"github.com/PeterZerlauth/Beckhoff/ads"
)

// portKind distinguishes router-allocated client ports from server ports
// declared in config and bound via CmdRegisterPort.
type portKind int

const (
	kindClient portKind = iota
	kindServer
)

// FrameHandler serves frames addressed to a registered server port. It is
// implemented by the server package (S3); the router only ever sees the
// interface. The returned header is used as the response header (the router
// stamps Source and InvokeId itself).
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

// allocatePort scans 30000..30000+NumPortsMax-1 for the first free slot
// (C++ AmsRouter::OpenPort). The caller must hold r.mu.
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

// portOf returns the entry for a port, or nil. The caller must hold r.mu.
func (r *Router) portOf(port uint16) *portEntry {
	return r.ports[port]
}

// ownsServerPort reports whether conn owns a registered server port (bound
// via CmdRegisterPort with a real port). deliverPush (H4) uses it to
// permit pushes from server connections: a server conn's amsConn.port is
// still the router-allocated pool port serveConn bound as kindClient —
// bindPort does not overwrite conn.port — so the kindServer entry in the
// port table, not conn.port, is what identifies a server conn. Route conns
// are never bound (conn.port == 0) and are handled separately. The caller
// must hold r.mu.
func (r *Router) ownsServerPort(conn *amsConn) bool {
	for _, p := range r.ports {
		if p.conn == conn && p.kind == kindServer {
			return true
		}
	}
	return false
}

// bindPort registers port on conn. For kindServer the port must be free and
// outside the client pool (30000..30127) — server ports are config-declared
// conventions (851 PLC, 300 IO, …). The caller must hold r.mu.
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

// ensureClientPort returns the conn's router-allocated client port, binding
// a fresh pool port if the conn does not own one yet. Real inbound conns
// always own one (serveConn allocates it at accept); the fallback covers
// conns that reach the control plane directly (unit tests). Used by both
// CmdOpenPort and CmdRegisterPort with port 0 (client registration). The
// caller must hold r.mu.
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

// inClientPool reports whether port lies in the client allocation range.
func inClientPool(port uint16) bool {
	return port >= uint16(ads.PortBase) && port < uint16(ads.PortBase+ads.NumPortsMax)
}

// releaseConnPorts releases every port bound to conn (used when an inbound
// connection closes). The caller must hold r.mu.
func (r *Router) releaseConnPorts(conn *amsConn) {
	for port, p := range r.ports {
		if p.conn == conn {
			delete(r.ports, port)
		}
	}
}
