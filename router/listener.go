package router

import (
	"bufio"
	"io"
	"net"
	"sync"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// amsConn wraps a TCP connection with a write mutex: several goroutines
// (the port's reader, route readers) may write response frames to the same
// connection, but only one at a time.
type amsConn struct {
	net.Conn
	writeMu sync.Mutex
	port    uint16 // router-allocated internal port
	isRoute bool   // true for route (outbound) conns: they forward requests
	// and legitimately run port 0, so they are exempt from the port-0
	// data-frame guard in handleFrame.

	// isTLS is true for TLS connections (Secure ADS). TLS connections use
	// headerless frames (no 6-byte TCP header).
	isTLS bool

	// claimedPort is the port the client claimed on the ADD (0x06) it
	// last forwarded (hdr.SourcePort of that request), used to restore
	// the client's port on device notification pushes (deliverPush).
	// Guarded by r.mu. AdsLib uses one port per connection, so one slot
	// per conn suffices; a conn claiming several ports keeps the last
	// (documented limitation).
	claimedPort uint16
}

// writeFrame serializes one frame and writes it to the connection. TLS conns
// (Secure ADS) use the headerless secure framing: no 6-byte TcpHeader.
func writeFrame(c *amsConn, hdr ads.Header, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.isTLS {
		_, err := c.Conn.Write(ads.EncodeFrameSecure(hdr, payload))
		return err
	}
	_, err := c.Conn.Write(ads.EncodeFrame(hdr, payload))
	return err
}

// serveConn is the reader goroutine for one inbound conn.
// It allocates the port, answers PortConnect, then serves frames.
//
// Known limitation: when the client port pool (30000–30127) is
// exhausted, the inbound conn gets a bare TCP close here; the
// rejection is logged so it is at least observable server-side.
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
		r.logf("port pool exhausted (%v); closing inbound connection", err)
		return
	}
	_ = r.bindPort(p, kindClient, ac, nil)
	ac.port = p
	r.mu.Unlock()

	br := bufio.NewReader(c)
	r.negotiatePortConnect(br, ac)
	r.readFrames(br, ac)
}

// negotiatePortConnect answers the raw PortConnect handshake when the
// conn opens with one; it never sends an unsolicited response.
func (r *Router) negotiatePortConnect(br *bufio.Reader, ac *amsConn) {
	prefix, err := br.Peek(6)
	if err != nil || !ads.IsPortConnectRequest(prefix) {
		return // no handshake: fall straight through to the frame loop
	}
	if _, err := io.ReadFull(br, make([]byte, ads.PortConnectRequestSize-6)); err != nil {
		return
	}
	// AdsLib clients parse any leading bytes as AoE frames, so the
	// response must only ever follow an actual request.
	_, _ = ac.Conn.Write(ads.EncodePortConnectResponse(r.netId, ac.port))
}

// readFrames is the per-connection frame reader: one DecodeFrame loop that
// feeds control frames to the control plane and everything else to the
// unified frame handler. It runs on inbound conns and on route conns.
func (r *Router) readFrames(rd io.Reader, ac *amsConn) {
	for {
		hdr, payload, err := ads.DecodeFrame(rd)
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

// readFramesSecure is the TLS twin of readFrames: it decodes headerless
// AoE frames (ads.DecodeFrameSecure, no 6-byte TCP header) and feeds them
// through the same control-plane / unified-handler dispatch. It runs on the
// server-side TLS listener's conns after the TlsConnectInfo exchange.
func (r *Router) readFramesSecure(ac *amsConn) {
	for {
		hdr, payload, err := ads.DecodeFrameSecure(ac)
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
//   - Device notification pushes (CmdDevNote 0x08) are classified by cmdId
//     first and delivered to their client conn (deliverPush): a push is
//     server-initiated, never matches the pending table, and the C++
//     client's Recv does the same cmdId-first classification
//     (standalone/AmsConnection.cpp:426-429);
//   - Response frames are matched against the pending-request table and
//     delivered to the local client conn that sent the original request;
//   - Request frames are dispatched (local port, error, or remote route).
func (r *Router) handleFrame(src *amsConn, hdr ads.Header, payload []byte) {
	// A data frame from a conn with no internal port can only come from a
	// route conn (route conns forward requests/responses and legitimately
	// run port 0). Any other port-0 frame is rejected: dispatching it would
	// let two port-0 conns collide on pendingKey{port:0, invokeId} and
	// cross-deliver each other's responses.
	if src.port == 0 && !src.isRoute {
		r.sendError(src, hdr, ads.ErrPortNotRegistered)
		return
	}
	if hdr.CmdId == ads.CmdDevNote {
		r.deliverPush(src, hdr, payload)
		return
	}
	if hdr.StateFlags == ads.StateFlagResponse {
		r.deliverResponse(hdr, payload)
		return
	}
	r.dispatch(src, hdr, payload)
}
