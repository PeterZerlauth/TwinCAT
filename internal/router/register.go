package router

import (
	"errors"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// isControlCmd reports a router control command.
func isControlCmd(cmdId uint16) bool {
	return cmdId == ads.CmdRegisterPort
}

// handleControlFrame answers router control frames.
// Only CmdRegisterPort remains.
func (r *Router) handleControlFrame(conn *amsConn, hdr ads.Header, payload []byte) {
	var result uint32
	var respPayload []byte

	switch hdr.CmdId {
	case ads.CmdRegisterPort:
		result, respPayload = r.registerPort(conn, payload)
	default:
		result = ads.ErrServiceNotSupported.Code
		respPayload = ads.ResultResponse{Result: result}.Encode()
	}

	r.writeResponse(conn, hdr, ads.Addr{NetId: r.netId, Port: hdr.SourcePort},
		result, respPayload)
}

// registerPort handles CmdRegisterPort.
// A server declares its port; port 0 registers a client.
func (r *Router) registerPort(conn *amsConn, payload []byte) (uint32, []byte) {
	req, err := ads.ParseRegisterPortRequest(payload)
	if err != nil {
		return ads.ErrClientInvalidParam.Code,
			ads.ResultResponse{Result: ads.ErrClientInvalidParam.Code}.Encode()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if req.Port == 0 {
		if _, err := r.ensureClientPort(conn); err != nil {
			code := func() *ads.Error {
				target := &ads.Error{}
				_ = errors.As(err, &target)
				return target
			}().Code
			return code, ads.ResultResponse{Result: code}.Encode()
		}
		return 0, ads.ResultResponse{Result: 0}.Encode()
	}
	if err := r.bindPort(req.Port, kindServer, conn, nil); err != nil {
		code := func() *ads.Error {
			target := &ads.Error{}
			_ = errors.As(err, &target)
			return target
		}().Code
		return code, ads.ResultResponse{Result: code}.Encode()
	}
	return 0, ads.ResultResponse{Result: 0}.Encode()
}

// writeResponse sends a response frame on conn,
// swapping Target/Source, echoing InvokeId.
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
	_ = writeFrame(conn, resp, payload)
}
