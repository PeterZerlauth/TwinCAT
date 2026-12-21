package router

import (
	"net"
	"sync"

	"github.com/PeterZerlauth/Beckhoff/ads"
)

// amsConn wraps a TCP connection with a write mutex: several goroutines
// (the port's reader, route readers) may write response frames to the same
// connection, but only one at a time.
type amsConn struct {
	net.Conn
	writeMu sync.Mutex
	port    uint16 // router-allocated internal port
}

// writeFrame serializes one frame and writes it to the connection.
func writeFrame(c *amsConn, hdr ads.Header, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err := c.Conn.Write(ads.EncodeFrame(hdr, payload))
	return err
}

// serveConn is the single reader goroutine for one inbound connection
// (client, server or remote router). On close it releases everything the
// conn owns.
func (r *Router) serveConn(c net.Conn) {
	ac := &amsConn{Conn: c}
	defer func() {
		r.cleanupConn(ac)
		c.Close()
	}()

	r.mu.Lock()
	p, err := r.allocatePort()
	if err != nil {
		r.mu.Unlock()
		return
	}
	_ = r.bindPort(p, kindClient, ac, nil)
	ac.port = p
	r.mu.Unlock()

	r.readFrames(ac)
}

// readFrames is the per-connection frame reader: one DecodeFrame loop that
// feeds control frames to the control plane and everything else to the
// unified frame handler. It runs on inbound conns and on route conns.
func (r *Router) readFrames(ac *amsConn) {
	for {
		hdr, payload, err := ads.DecodeFrame(ac)
		if err != nil {
			return
		}
		if isControlCmd(hdr.CmdId) {
			r.handleControlFrame(ac, hdr, payload)
			continue
		}
		r.handleFrame(ac, hdr, payload)
	}
}

// cleanupConn releases ports and pending requests owned by a closed conn.
func (r *Router) cleanupConn(ac *amsConn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.releaseConnPorts(ac)
	r.dropPendingFor(ac)
}

// handleFrame applies the unified frame logic to one decoded frame:
//
//   - Response frames are matched against the pending-request table and
//     delivered to the local client conn that sent the original request;
//   - Request frames are dispatched (local port, error, or remote route).
func (r *Router) handleFrame(src *amsConn, hdr ads.Header, payload []byte) {
	if hdr.StateFlags == ads.StateFlagResponse {
		r.deliverResponse(hdr, payload)
		return
	}
	r.dispatch(src, hdr, payload)
}
