package router

import (
	"github.com/PeterZerlauth/Beckhoff/ads"
)

// isControlCmd reports whether cmdId is one of the private control-plane
// commands handled by the router itself (not forwarded, not dispatched).
func isControlCmd(cmdId uint16) bool {
	return cmdId == ads.CmdOpenPort || cmdId == ads.CmdClosePort || cmdId == ads.CmdRegisterPort
}

// handleControlFrame processes a private control-plane frame from an inbound
// connection and writes the response back on the same connection.
//
//   - CmdOpenPort:     report the client port the conn already owns (the
//     internal port serveConn allocated for it). Exhaustion → 0x0508.
//   - CmdClosePort:    release a client port owned by conn and clear the
//     conn's port identity, reply {result}.
//   - CmdRegisterPort: bind a config-declared server port to conn, reply
//     {result}. Taken or in the client pool → 0x0506.
func (r *Router) handleControlFrame(conn *amsConn, hdr ads.Header, payload []byte) {
	var result uint32
	var respPayload []byte

	switch hdr.CmdId {
	case ads.CmdOpenPort:
		result, respPayload = r.openPort(conn, hdr, payload)
	case ads.CmdClosePort:
		result, respPayload = r.closePort(conn, hdr, payload)
	case ads.CmdRegisterPort:
		result, respPayload = r.registerPort(conn, hdr, payload)
	default:
		result = uint32(ads.ErrServiceNotSupported.Code)
		respPayload = ads.ResultResponse{Result: result}.Encode()
	}

	r.writeResponse(conn, hdr, ads.Addr{NetId: r.netId, Port: hdr.SourcePort},
		result, respPayload)
}

// openPort handles CmdOpenPort and reports the client port the requesting
// connection owns.
//
// Every inbound conn already owns the router-allocated internal port that
// serveConn bound for it — that port is what forwarded frames carry as
// SourcePort and what pending requests are keyed on — so this command
// reports that port instead of allocating a second one: the returned port
// is the conn's wire identity, and opening twice on the same conn returns
// the same port (the AMS model is one client port per connection).
// A conn that reached the control plane without a port (only unit tests
// do) gets one allocated now.
func (r *Router) openPort(conn *amsConn, hdr ads.Header, payload []byte) (uint32, []byte) {
	req, err := ads.ParseOpenPortRequest(payload)
	if err != nil {
		return uint32(ads.ErrClientInvalidParam.Code),
			ads.OpenPortResponse{Result: uint32(ads.ErrClientInvalidParam.Code)}.Encode()
	}
	_ = req // netId is informational; binding uses the router's NetId

	r.mu.Lock()
	defer r.mu.Unlock()

	port, err := r.ensureClientPort(conn)
	if err != nil {
		code := uint32(err.(*ads.Error).Code)
		return code, ads.OpenPortResponse{Result: code}.Encode()
	}
	return 0, ads.OpenPortResponse{Result: 0, Port: port}.Encode()
}

// closePort handles CmdClosePort: the port must be a client port owned by
// the requesting connection. Releasing it also clears the conn's port so a
// subsequent CmdOpenPort allocates a fresh one; a conn without a port must
// not send data frames until it reopens.
func (r *Router) closePort(conn *amsConn, hdr ads.Header, payload []byte) (uint32, []byte) {
	req, err := ads.ParseClosePortRequest(payload)
	if err != nil {
		return uint32(ads.ErrClientInvalidParam.Code),
			ads.ResultResponse{Result: uint32(ads.ErrClientInvalidParam.Code)}.Encode()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	p := r.portOf(req.Port)
	if p == nil || p.kind != kindClient || p.conn != conn {
		return uint32(ads.ErrPortNotRegistered.Code),
			ads.ResultResponse{Result: uint32(ads.ErrPortNotRegistered.Code)}.Encode()
	}
	r.releasePort(req.Port)
	if conn.port == req.Port {
		conn.port = 0
	}
	return 0, ads.ResultResponse{Result: 0}.Encode()
}

// registerPort handles CmdRegisterPort: a server declares its port
// (e.g. 851). The port must be free and outside the client pool; the
// request's NetId is informational — local ports always carry the router's
// NetId.
//
// Port 0 registers the conn as a *client* instead (decision 2026-12-22:
// "Port 0 in a register request means register a client"): the conn keeps
// the router-allocated pool port serveConn bound for it — and one is
// allocated if missing, the same ensure CmdOpenPort performs. The response
// stays ResultResponse; the assigned port is reported by CmdOpenPort.
func (r *Router) registerPort(conn *amsConn, hdr ads.Header, payload []byte) (uint32, []byte) {
	req, err := ads.ParseRegisterPortRequest(payload)
	if err != nil {
		return uint32(ads.ErrClientInvalidParam.Code),
			ads.ResultResponse{Result: uint32(ads.ErrClientInvalidParam.Code)}.Encode()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if req.Port == 0 {
		if _, err := r.ensureClientPort(conn); err != nil {
			code := uint32(err.(*ads.Error).Code)
			return code, ads.ResultResponse{Result: code}.Encode()
		}
		return 0, ads.ResultResponse{Result: 0}.Encode()
	}
	if err := r.bindPort(req.Port, kindServer, conn, nil); err != nil {
		code := uint32(err.(*ads.Error).Code)
		return code, ads.ResultResponse{Result: code}.Encode()
	}
	return 0, ads.ResultResponse{Result: 0}.Encode()
}

// writeResponse sends a response frame back on conn: Target/Source swapped
// relative to the request, same InvokeId and CmdId, StateFlags=Response.
// A non-zero errorCode is carried in the header (standard ADS behaviour).
func (r *Router) writeResponse(conn *amsConn, req ads.Header, src ads.Addr, errorCode uint32, payload []byte) {
	resp := ads.Header{
		TargetNetId: req.SourceNetId,
		TargetPort:  req.SourcePort,
		SourceNetId: src.NetId,
		SourcePort:  src.Port,
		CmdId:       req.CmdId,
		StateFlags:  ads.StateFlagResponse,
		Length:      uint32(len(payload)),
		ErrorCode:   errorCode,
		InvokeId:    req.InvokeId,
	}
	writeFrame(conn, resp, payload)
}
