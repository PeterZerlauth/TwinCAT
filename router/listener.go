package router

import (
	"bufio"
	"io"
	"net"
	"sync"
	"sync/atomic"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// amsConn wraps a TCP conn with a mutex-guarded writer.
type amsConn struct {
	net.Conn
	writeMu sync.Mutex
	port    uint16 // router-allocated internal port
	isRoute bool   // route conns run port 0; exempt from the port-0 guard

	// isTLS: TLS conns use headerless frames (no TCP header).
	isTLS bool

	// sendOnly: unidirectional route conn; inbound
	// ADS requests are refused (pushes/responses flow).
	sendOnly bool

	// writeBuf is the reused outbound-frame buffer for
	// the non-TLS path; guarded by writeMu, so only one
	// writer touches it at a time. Skips the per-frame
	// make on the forward/response hot path.
	writeBuf []byte

	// claimedPort is the client's claimed port for
	// pushes; deliverPush restores it. Guarded by r.mu.
	claimedPort uint16

	// misses: consecutive pending timeouts
	// attributed to this route conn; any received
	// frame resets it. Atomic, read by the reaper.
	misses atomic.Int32
}

// writeFrame serializes and writes one frame to the conn.
// TLS conns use headerless secure framing.
func writeFrame(c *amsConn, hdr ads.Header, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.isTLS {
		_, err := c.Write(ads.EncodeFrameSecure(hdr, payload))
		return err
	}
	// Reuse the per-conn buffer: EncodeFrame is
	// EncodeFrameSplit(hdr, payload, nil).
	frame := ads.EncodeFrameSplitInto(c.writeBuf, hdr, payload, nil)
	c.writeBuf = frame
	_, err := c.Write(frame)
	return err
}

// serveConn is the reader goroutine for inbound conns.
// Allocates a port, answers PortConnect, serves frames.
func (r *Router) serveConn(c net.Conn) {
	// Disable Nagle, as the AdsLib reference does.
	if tcp, ok := c.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	ac := &amsConn{Conn: c}
	defer func() {
		if ac.port != 0 {
			r.log.Info("client disconnected", "port", ac.port)
		}
		r.cleanupConn(ac)
		_ = c.Close()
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
	r.log.Info("client connected", "port", p, "addr", c.RemoteAddr())

	br := bufio.NewReader(c)
	r.negotiatePortConnect(br, ac)
	r.readFrames(br, ac)
}

// negotiatePortConnect answers the PortConnect handshake
// if the conn opens with one; never unsolicited.
func (r *Router) negotiatePortConnect(br *bufio.Reader, ac *amsConn) {
	prefix, err := br.Peek(6)
	if err != nil || !ads.IsPortConnectRequest(prefix) {
		return // no handshake: fall straight through to the frame loop
	}
	if _, err := io.ReadFull(br, make([]byte, ads.PortConnectRequestSize-6)); err != nil {
		return
	}
	// Only answer an actual request: AdsLib parses
	// any leading bytes as AoE frames.
	_, _ = ac.Write(ads.EncodePortConnectResponse(r.netId, ac.port))
}

// readFrames is the per-connection frame reader loop.
// It runs on inbound and route conns.
func (r *Router) readFrames(rd io.Reader, ac *amsConn) {
	for {
		hdr, payload, err := ads.DecodeFrame(rd)
		if err != nil {
			return
		}
		if ac.isRoute {
			ac.misses.Store(0) // a frame proves the peer alive
		}
		if isControlCmd(hdr.CmdId) {
			r.handleControlFrame(ac, hdr, payload)
			continue
		}
		r.handleFrame(ac, hdr, payload)
	}
}

// readFramesSecure decodes headerless secure frames.
// It is the TLS twin of readFrames.
func (r *Router) readFramesSecure(ac *amsConn) {
	for {
		hdr, payload, err := ads.DecodeFrameSecure(ac)
		if err != nil {
			return
		}
		if ac.isRoute {
			ac.misses.Store(0) // a frame proves the peer alive
		}
		if isControlCmd(hdr.CmdId) {
			r.handleControlFrame(ac, hdr, payload)
			continue
		}
		r.handleFrame(ac, hdr, payload)
	}
}

// cleanupConn releases ports and pending state of a conn.
func (r *Router) cleanupConn(ac *amsConn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.releaseConnPorts(ac)
	r.dropPendingFor(ac)
}

// handleFrame applies the unified frame logic.
// Pushes, responses and requests get distinct handling.
func (r *Router) handleFrame(src *amsConn, hdr ads.Header, payload []byte) {
	// Only route conns may run port 0; port-0 data
	// frames from elsewhere would collide on pendingKey.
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
	if src.sendOnly {
		r.refuseInbound(src, hdr)
		return
	}
	r.dispatch(src, hdr, payload)
}
