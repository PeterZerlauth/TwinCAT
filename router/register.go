package router

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// isControlCmd reports whether cmdId is a router control-plane command
// handled by the router itself (not forwarded, not dispatched).
func isControlCmd(cmdId uint16) bool {
	return cmdId == ads.CmdRegisterPort
}

// handleControlFrame answers router control-plane frames on the conn
// that sent them. Only CmdRegisterPort remains: PortConnect (a raw
// pre-frame handshake in serveConn) replaced CmdOpenPort/CmdClosePort.
func (r *Router) handleControlFrame(conn *amsConn, hdr ads.Header, payload []byte) {
	var result uint32
	var respPayload []byte

	switch hdr.CmdId {
	case ads.CmdRegisterPort:
		result, respPayload = r.registerPort(conn, hdr, payload)
	default:
		result = uint32(ads.ErrServiceNotSupported.Code)
		respPayload = ads.ResultResponse{Result: result}.Encode()
	}

	r.writeResponse(conn, hdr, ads.Addr{NetId: r.netId, Port: hdr.SourcePort},
		result, respPayload)
}

// registerPort handles CmdRegisterPort: a server declares its port
// (e.g. 851). The port must be free and outside the client pool; the
// request's NetId is informational — local ports always carry the router's
// NetId.
//
// Port 0 registers the conn as a *client* instead (decision 2026-12-22:
// "Port 0 in a register request means register a client"): the conn keeps
// the router-allocated pool port serveConn bound for it — and one is
// allocated if missing (ensureClientPort). The response stays
// ResultResponse; the assigned port is reported by the PortConnect
// handshake.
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
