package router

import (
	"errors"
	"syscall"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// defaultRequestTimeout is the pending-request lifetime.
const defaultRequestTimeout = 30 * time.Second

// pendingKey identifies a pending forwarded request.
type pendingKey struct {
	port     uint16
	invokeId uint32
}

// pendingReq is one outstanding forwarded request.
type pendingReq struct {
	conn       *amsConn   // local client conn to answer
	req        ads.Header // request frame that created it
	route      *route     // remote route it went out on (local: nil)
	routeConn  *amsConn   // route conn it was written to (local: nil)
	clientPort uint16     // port the client claimed on its request
	deadline   time.Time  // stale after this
}

// dispatch routes one request frame to a local port,
// or to a remote route.
func (r *Router) dispatch(src *amsConn, hdr ads.Header, payload []byte) {
	if r.log.Enabled() {
		r.log.Logf("req target=%s:%d cmd=0x%04X len=%d invokeId=%d",
			hdr.TargetNetId, hdr.TargetPort, hdr.CmdId, len(payload), hdr.InvokeId)
	}
	target := r.resolveTarget(src, hdr.TargetNetId)

	if target == r.netId {
		r.dispatchLocal(src, hdr, payload)
		return
	}
	r.dispatchRemote(src, hdr, payload, target)
}

// resolveTarget maps a target NetId to the identity
// this router dispatches locally.
func (r *Router) resolveTarget(src *amsConn, netId ads.NetId) ads.NetId {
	if netId.IsZero() {
		return r.netId
	}
	if netId == ads.NetIdLocalhost && !src.isRoute {
		return r.netId
	}
	return netId
}

// dispatchLocal handles requests for a local NetId.
// Client ports get a port-not-registered error.
func (r *Router) dispatchLocal(src *amsConn, hdr ads.Header, payload []byte) {
	r.mu.Lock()
	p := r.portOf(hdr.TargetPort)
	r.mu.Unlock()

	if p == nil || p.kind == kindClient {
		r.sendError(src, hdr, ads.ErrPortNotRegistered)
		return
	}

	if p.handler != nil {
		r.dispatchLocalInProcess(src, hdr, payload, p)
		return
	}
	if p.conn == nil {
		r.sendError(src, hdr, ads.ErrPortNotRegistered)
		return
	}
	r.dispatchLocalForwarded(src, hdr, payload, p)
}

// dispatchLocalInProcess calls the port's Go handler
// and writes the response back.
func (r *Router) dispatchLocalInProcess(src *amsConn, hdr ads.Header, payload []byte, p *portEntry) {
	// Record the claimed port so deliverPush can
	// restore it on pushes.
	r.recordPushPort(src, hdr)
	srcAddr := ads.Address{NetId: hdr.SourceNetId, Port: hdr.SourcePort}
	_, respPayload, err := p.handler.HandleFrame(srcAddr, hdr, payload)

	out := ads.Header{
		TargetNetId: hdr.SourceNetId,
		TargetPort:  hdr.SourcePort,
		SourceNetId: r.netId,
		SourcePort:  hdr.TargetPort,
		CmdId:       hdr.CmdId,
		StateFlags:  ads.StateFlagResponse,
		Length:      uint32(len(respPayload)),
		InvokeId:    hdr.InvokeId,
	}
	if err != nil {
		out.ErrorCode = ads.ErrorCode(err)
		if respPayload == nil {
			respPayload = []byte{}
		}
	}
	_ = writeFrame(src, out, respPayload)
}

// dispatchLocalForwarded writes the request to an
// out-of-process server and records the pending.
func (r *Router) dispatchLocalForwarded(src *amsConn, hdr ads.Header, payload []byte, p *portEntry) {
	fwd := hdr
	if fwd.SourceNetId.IsZero() {
		fwd.SourceNetId = r.netId
	}
	fwd.SourcePort = src.port
	fwd.Length = uint32(len(payload))
	key := pendingKey{port: src.port, invokeId: hdr.InvokeId}
	r.addPending(key, &pendingReq{conn: src, clientPort: hdr.SourcePort, deadline: r.pendingTimeout()})
	r.recordPushPort(src, hdr)

	if err := writeFrame(p.conn, fwd, payload); err != nil {
		r.dropPendingKey(key)
		r.sendError(src, hdr, ads.ErrTcpSend)
	}
}

// recordPushPort remembers the port a client conn
// claimed on ADD; deliverPush restores it.
func (r *Router) recordPushPort(src *amsConn, hdr ads.Header) {
	if hdr.CmdId != ads.CmdAddDevNote {
		return
	}
	r.mu.Lock()
	src.claimedPort = hdr.SourcePort
	r.mu.Unlock()
}

// dialErrCode maps a route's dial failure to a
// precise AMS code (closed route: 0x0007).
func dialErrCode(err error) *ads.Error {
	var de *dialError
	if !errors.As(err, &de) {
		return ads.ErrMissingRoute
	}
	if de.tls {
		return ads.ErrTlsSend
	}
	if errors.Is(de.err, syscall.ECONNREFUSED) {
		return ads.ErrPortNotConnected
	}
	return ads.ErrHostUnreachable
}

// dispatchRemote forwards a request to a remote NetId.
func (r *Router) dispatchRemote(src *amsConn, hdr ads.Header, payload []byte, target ads.NetId) {
	rt, err := r.routeFor(target)
	if err != nil {
		r.sendError(src, hdr, ads.ErrMissingRoute)
		return
	}

	conn, err := rt.ensureConn()
	if err != nil {
		r.sendError(src, hdr, dialErrCode(err))
		return
	}

	r.addPending(pendingKey{port: src.port, invokeId: hdr.InvokeId},
		&pendingReq{conn: src, req: hdr, route: rt, routeConn: conn,
			clientPort: hdr.SourcePort, deadline: r.pendingTimeout()})
	r.recordPushPort(src, hdr)

	// Stamp Source; EncodeFrame does not rewrite Length.
	fwd := hdr
	fwd.SourceNetId = r.netId
	fwd.SourcePort = src.port
	fwd.Length = uint32(len(payload))
	if err := writeFrame(conn, fwd, payload); err != nil {
		r.dropPendingKey(pendingKey{port: src.port, invokeId: hdr.InvokeId})
		r.sendError(src, hdr, ads.ErrTcpSend)
	}
}

// deliverResponse matches a response against the
// pending table and writes it back to the client.
func (r *Router) deliverResponse(hdr ads.Header, payload []byte) {
	key := pendingKey{port: hdr.TargetPort, invokeId: hdr.InvokeId}

	r.mu.Lock()
	pr, ok := r.pending[key]
	if ok {
		delete(r.pending, key)
	}
	r.mu.Unlock()

	if !ok || time.Now().After(pr.deadline) {
		return
	}
	// Restore the client's claimed port: AdsLib
	// matches responses by that port.
	out := hdr
	out.TargetPort = pr.clientPort
	_ = writeFrame(pr.conn, out, payload)
}

// deliverPush routes a notification push to the
// client conn, restoring its claimed port.
func (r *Router) deliverPush(src *amsConn, hdr ads.Header, payload []byte) {
	r.mu.Lock()
	// H4: only server or route conns may push.
	if !src.isRoute && !r.ownsServerPort(src) {
		r.mu.Unlock()
		return // Drop: local clients cannot push
	}
	// Only this router can deliver the push; drops
	// anything addressed elsewhere.
	if hdr.TargetNetId != r.netId &&
		(hdr.TargetNetId != ads.NetIdLocalhost || src.isRoute) {
		r.mu.Unlock()
		return
	}

	p := r.portOf(hdr.TargetPort)
	var conn *amsConn
	var claimed uint16
	if p != nil && p.kind == kindClient {
		conn = p.conn
		claimed = conn.claimedPort
	}
	r.mu.Unlock()
	if conn == nil {
		return
	}
	out := hdr
	if claimed != 0 {
		out.TargetPort = claimed
	}
	_ = writeFrame(conn, out, payload)
}

// sendError writes an error response back to the
// requesting conn.
func (r *Router) sendError(src *amsConn, req ads.Header, err error) {
	resp := ads.Header{
		TargetNetId: req.SourceNetId,
		TargetPort:  req.SourcePort,
		SourceNetId: r.netId,
		SourcePort:  req.TargetPort,
		CmdId:       req.CmdId,
		StateFlags:  ads.StateFlagResponse,
		ErrorCode:   ads.ErrorCode(err),
		InvokeId:    req.InvokeId,
	}
	_ = writeFrame(src, resp, []byte{})
}

// refuseInbound answers a request that arrived over
// a unidirectional (send-only) route. The 0x001E code
// is this port's choice; TwinCAT interop unverified.
func (r *Router) refuseInbound(src *amsConn, hdr ads.Header) {
	r.log.Warn("refuse inbound on unidirectional route",
		"source", hdr.SourceNetId.String(), "cmd", hdr.CmdId)
	r.sendError(src, hdr, ads.ErrAccessDeniedGlobal)
}

// addPending records an outstanding forwarded request.
func (r *Router) addPending(key pendingKey, pr *pendingReq) {
	r.mu.Lock()
	if r.pending == nil {
		r.pending = make(map[pendingKey]*pendingReq)
	}
	r.pending[key] = pr
	r.mu.Unlock()
}

// dropPendingKey removes one pending entry.
func (r *Router) dropPendingKey(key pendingKey) {
	r.mu.Lock()
	delete(r.pending, key)
	r.mu.Unlock()
}

// dropPendingFor removes all pending entries for
// a conn. Caller must hold r.mu.
func (r *Router) dropPendingFor(conn *amsConn) {
	for key, pr := range r.pending {
		if pr.conn == conn {
			delete(r.pending, key)
		}
	}
}

// failPendingOnConn answers every pending request
// written to c with err; the conn is gone, so those
// requests can never complete. It returns the count.
func (r *Router) failPendingOnConn(c *amsConn, err error) int {
	r.mu.Lock()
	var lost []*pendingReq
	for key, pr := range r.pending {
		if pr.routeConn != c {
			continue
		}
		delete(r.pending, key)
		lost = append(lost, pr)
	}
	r.mu.Unlock()

	for _, pr := range lost {
		r.sendError(pr.conn, pr.req, err)
	}
	return len(lost)
}

// pendingTimeout returns the request deadline.
func (r *Router) pendingTimeout() time.Time {
	d := r.requestTimeout
	if d <= 0 {
		d = defaultRequestTimeout
	}
	return time.Now().Add(d)
}
