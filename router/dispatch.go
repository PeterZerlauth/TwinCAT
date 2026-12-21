package router

import (
	"errors"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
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
//  2. target NetId is local (or unset) but the port is unknown → error
//     response (port not registered);
//  3. target NetId is remote → look up the route, record the pending
//     request, stamp Source with the local addr of the requesting port and
//     write the frame to the route conn.
func (r *Router) dispatch(src *amsConn, hdr ads.Header, payload []byte) {
	target := r.resolveTarget(hdr.TargetNetId)

	if target == r.netId {
		r.dispatchLocal(src, hdr, payload)
		return
	}
	r.dispatchRemote(src, hdr, payload, target)
}

// resolveTarget maps an unset (zero) target NetId to the router's own NetId;
// everything else is returned unchanged.
func (r *Router) resolveTarget(netId ads.NetId) ads.NetId {
	if netId.IsZero() {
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
// never serve requests; DEVICENOTE pushes come in phase 2).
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

	if err := writeFrame(p.conn, fwd, payload); err != nil {
		r.dropPendingKey(key)
		r.sendError(src, hdr, ads.ErrTcpSend)
	}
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
