package server

import (
	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// HandleFrame dispatches one inbound request frame.
// Protocol errors travel in the payload Result code.
func (s *Server) HandleFrame(src ads.Addr, hdr ads.Header, payload []byte) (ads.Header, []byte, error) {
	respPayload := s.dispatch(src, hdr.CmdId, payload)
	return responseHeader(hdr, respPayload), respPayload, nil
}

// dispatch routes one request frame by cmdId.
// Unknown cmds answer ErrServiceNotSupported.
func (s *Server) dispatch(src ads.Addr, cmdId uint16, payload []byte) []byte {
	if s.log.Enabled() {
		s.log.Logf("req src=%s:%d cmd=0x%04X len=%d", src.NetId, src.Port, cmdId, len(payload))
	}
	switch cmdId {
	case ads.CmdReadDeviceInfo:
		return s.deviceInfoPayload()
	case ads.CmdRead:
		return s.handleRead(payload)
	case ads.CmdWrite:
		return s.handleWrite(payload)
	case ads.CmdReadState:
		return s.handleReadState()
	case ads.CmdWriteControl:
		return s.handleWriteControl(payload)
	case ads.CmdReadWrite:
		return s.handleReadWrite(payload)
	case ads.CmdAddDevNote:
		return s.handleAddDevNote(src, payload)
	case ads.CmdDelDevNote:
		return s.handleDelDevNote(payload)
	default:
		return s.resultPayload(ads.ErrServiceNotSupported.Code)
	}
}

// responseHeader swaps the request's addresses.
// ErrorCode stays 0; errors travel in the payload.
func responseHeader(req ads.Header, respPayload []byte) ads.Header {
	return ads.Header{
		TargetNetId: req.SourceNetId,
		TargetPort:  req.SourcePort,
		SourceNetId: req.TargetNetId,
		SourcePort:  req.TargetPort,
		CmdId:       req.CmdId,
		StateFlags:  ads.StateFlagResponse,
		Length:      uint32(len(respPayload)),
		InvokeId:    req.InvokeId,
	}
}
