package router

import (
	"errors"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// defaultRequestTimeout bounds how long a forwarded request stays in the
// pending table before its response is considered stale. Client ports are
// synchronous (one outstanding request per port), so the table holds at
// most one entry per client connection; expiry is checked lazily on
// delivery and entries are dropped when their conn closes.
const defaultRequestTimeout = 30 * time.Second

// pendingKey identifies an outstanding forwarded request by the local
// client port that sent it and the request's invoke id.
type pendingKey struct {
	port     uint16
	invokeId uint32
}

// pendingReq is one outstanding request that was forwarded to a local
// server port's handler or to a remote router.
type pendingReq struct {
	conn       *amsConn  // local client conn to answer
	clientPort uint16    // port the client claimed on its request (hdr.SourcePort)
	deadline   time.Time // stale after this
}

// dispatch routes one request frame (R5):
//
//  1. target is a registered LOCAL port → in-process handlers are called
//     synchronously; out-of-process servers get the frame written to their
//     conn (pending table tracks the reply);
//  2. target NetId is local (or unset — or the localhost alias from a
//     local conn, see resolveTarget) but the port is unknown → error
//     response (port not registered);
//  3. target NetId is remote → look up the route, record the pending
//     request, stamp Source with the local addr of the requesting port and
//     write the frame to the route conn.
func (r *Router) dispatch(src *amsConn, hdr ads.Header, payload []byte) {
	target := r.resolveTarget(src, hdr.TargetNetId)

	if target == r.netId {
		r.dispatchLocal(src, hdr, payload)
		return
	}
	r.dispatchRemote(src, hdr, payload, target)
}

// resolveTarget maps a target NetId to the identity under which this router
// dispatches locally:
//
//   - an unset (zero) target → the router's own NetId;
//   - the localhost alias ads.NetIdLocalhost (127.0.0.1.1.1) from a local
//     (non-route) conn → the router's own NetId: a client on this host
//     addresses a server on the same host with the localhost alias,
//     whatever this router's configured NetId is, and no route is needed —
//     this reproduces the observable Beckhoff behaviour (the C++ tooling,
//     e.g. tcadstool, addresses the local system as 127.0.0.1.1.1);
//   - anything else → unchanged.
//
// The alias never crosses a route: frames arriving from a route conn keep
// strict semantics — "this host" means the sender's host, so a remote
// router must address this system by its real NetId.
func (r *Router) resolveTarget(src *amsConn, netId ads.NetId) ads.NetId {
	if netId.IsZero() {
		return r.netId
	}
	if netId == ads.NetIdLocalhost && !src.isRoute {
		return r.netId
	}
	return netId
}

// dispatchLocal handles requests addressed to a local NetId.
//
// Two server flavours are supported:
//
//   - in-process (portEntry.handler != nil): the handler is called
//     synchronously and the response written straight back to the
//     requesting conn;
//   - out-of-process (handler == nil, e.g. registered via CmdRegisterPort):
//     the request frame is written to the server's conn and recorded in the
//     pending table; the server's own reader answers it on that conn and
//     deliverResponse routes the reply back to the client.
//
// Frames addressed to client ports are not delivered to them: the requester
// gets a port-not-registered error like for unknown ports (client ports
// never serve requests). Device notification pushes (0x08) never reach
// dispatch: handleFrame classifies them by cmdId first and delivers them
// with deliverPush.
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

// dispatchLocalInProcess calls the port's Go handler synchronously and
// writes the response back to the requesting conn.
func (r *Router) dispatchLocalInProcess(src *amsConn, hdr ads.Header, payload []byte, p *portEntry) {
	// Same push contract as the forwarded paths: an ADD (0x06) records the
	// client's claimed port so deliverPush can restore it on pushes the
	// handler's server sends back over its own conn.
	r.recordPushPort(src, hdr)
	srcAddr := ads.Addr{NetId: hdr.SourceNetId, Port: hdr.SourcePort}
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
		out.ErrorCode = errorCode(err)
		if respPayload == nil {
			respPayload = []byte{}
		}
	}
	writeFrame(src, out, respPayload)
}

// dispatchLocalForwarded writes the request to an out-of-process server's
// conn and records the pending request so the server's reply finds its way
// back to the client.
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

// recordPushPort remembers the port a client conn claimed when it
// forwarded an ADD (0x06), so deliverPush can restore the claimed port on
// the pushes coming back: the server addresses a push to the request's
// source addr, which dispatchLocalForwarded/dispatchRemote stamped with
// the conn's router-internal port (fwd.SourcePort = src.port). The C++
// client's dispatcher is keyed on {targetPort, sourceAms} using the port
// the client opened (standalone/AmsConnection.cpp:356-357), so the push
// must go back out with that port, not the internal one.
//
// Last ADD wins per conn: AdsLib uses one port per connection, so the slot
// never has to distinguish concurrent ADDs from one conn (documented
// limitation). The caller must not hold r.mu.
func (r *Router) recordPushPort(src *amsConn, hdr ads.Header) {
	if hdr.CmdId != ads.CmdAddDevNote {
		return
	}
	r.mu.Lock()
	src.claimedPort = hdr.SourcePort
	r.mu.Unlock()
}

// dispatchRemote forwards a request addressed to a remote NetId.
func (r *Router) dispatchRemote(src *amsConn, hdr ads.Header, payload []byte, target ads.NetId) {
	rt, err := r.routeFor(target)
	if err != nil {
		r.sendError(src, hdr, ads.ErrMissingRoute)
		return
	}

	conn, err := rt.ensureConn()
	if err != nil {
		r.sendError(src, hdr, ads.ErrMissingRoute)
		return
	}

	// Record the outstanding request so the response can find its way
	// back to the local client conn.
	r.addPending(pendingKey{port: src.port, invokeId: hdr.InvokeId},
		&pendingReq{conn: src, clientPort: hdr.SourcePort, deadline: r.pendingTimeout()})
	r.recordPushPort(src, hdr)

	// Stamp Source with the local addr of the requesting port and Length
	// with the payload size (EncodeFrame does not rewrite it).
	fwd := hdr
	fwd.SourceNetId = r.netId
	fwd.SourcePort = src.port
	fwd.Length = uint32(len(payload))
	if err := writeFrame(conn, fwd, payload); err != nil {
		r.dropPendingKey(pendingKey{port: src.port, invokeId: hdr.InvokeId})
		r.sendError(src, hdr, ads.ErrTcpSend)
	}
}

// deliverResponse matches a response frame against the pending table and
// writes it back to the local client conn that sent the original request.
// Unmatched or stale responses are dropped.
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
	// Re-address the response to the port the client actually claimed.
	// The request was forwarded with the router-allocated internal port
	// as SourcePort (dispatchLocalForwarded / dispatchRemote), so the
	// reply comes back addressed to that internal port. AdsLib matches
	// responses by the local port the client opened, so TargetPort must
	// be restored or the client drops the reply into an empty queue slot.
	out := hdr
	out.TargetPort = pr.clientPort
	writeFrame(pr.conn, out, payload)
}

// deliverPush routes a device notification push (CmdDevNote, 0x08) from a
// server conn to the client conn the notification belongs to. The server
// addressed the push to the client's router-internal port — the ADD
// request's source port, stamped by dispatchLocalForwarded /
// dispatchRemote — with the router's NetId as target. The router restores
// the client's claimed port (recorded on the conn by recordPushPort) so
// the client's dispatcher, keyed on {targetPort, sourceAms} with the port
// the client opened, finds the notification's ring
// (standalone/AmsConnection.cpp:356-357).
//
// Pushes are never matched against the pending table: they answer no
// outstanding request, and the C++ client classifies 0x08 by cmdId before
// any response handling (standalone/AmsConnection.cpp:426-429). An
// unknown or non-client target port drops the push silently — there is no
// requester to answer.
func (r *Router) deliverPush(src *amsConn, hdr ads.Header, payload []byte) {
	r.mu.Lock()
	// Source validation (H4): only server or route connections may push.
	// A route conn is flagged isRoute and runs port 0. A server conn owns
	// a registered kindServer port — its src.port is still the pool port
	// serveConn bound as kindClient, so the port table, not src.port, is
	// what identifies it. A local client conn owns only a pool port and
	// is rejected: it cannot push notifications. Testing on !isRoute
	// (rather than src.port != 0) also closes the loophole where a client
	// conn whose port was cleared by CmdClosePort would pass the old
	// check; handleFrame's port-0 guard already rejects such frames
	// earlier, this is belt-and-suspenders.
	if !src.isRoute && !r.ownsServerPort(src) {
		r.mu.Unlock()
		return // Drop: local clients cannot push
	}
	// The push must be addressed to this router's NetId (or, from a local
	// server, to the localhost alias — the same rule resolveTarget applies
	// to requests): only this router can deliver it to a local client port.
	// A push addressed elsewhere is malformed (or a cross-router push this
	// router has no delivery path for) and is dropped (H4 note).
	if hdr.TargetNetId != r.netId &&
		!(hdr.TargetNetId == ads.NetIdLocalhost && !src.isRoute) {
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
	writeFrame(conn, out, payload)
}

// sendError writes an error response (no payload) back to the requesting
// conn, carrying the ADS error code in the header.
func (r *Router) sendError(src *amsConn, req ads.Header, err error) {
	resp := ads.Header{
		TargetNetId: req.SourceNetId,
		TargetPort:  req.SourcePort,
		SourceNetId: r.netId,
		SourcePort:  req.TargetPort,
		CmdId:       req.CmdId,
		StateFlags:  ads.StateFlagResponse,
		ErrorCode:   errorCode(err),
		InvokeId:    req.InvokeId,
	}
	writeFrame(src, resp, []byte{})
}

// errorCode extracts an ADS code from a Go error: *ads.Error carries its
// code; anything else is reported as a generic device error.
func errorCode(err error) uint32 {
	var ae *ads.Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	return uint32(ads.ErrDeviceError.Code)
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

// dropPendingFor removes every pending entry whose response would go to
// the given conn (used when a conn closes). The caller must hold r.mu.
func (r *Router) dropPendingFor(conn *amsConn) {
	for key, pr := range r.pending {
		if pr.conn == conn {
			delete(r.pending, key)
		}
	}
}

// pendingTimeout returns the router's request timeout (default if unset).
func (r *Router) pendingTimeout() time.Time {
	d := r.requestTimeout
	if d <= 0 {
		d = defaultRequestTimeout
	}
	return time.Now().Add(d)
}
