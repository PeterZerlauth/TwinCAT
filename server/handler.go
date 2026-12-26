package server

import (
	"sync"

	"github.com/PeterZerlauth/TwinCAT/ads"
	zalloc "github.com/PeterZerlauth/TwinCAT/server/internal_zalloc"
)

// arenaPool supplies per-call scratch arenas.
// Each checkout is exclusive and reset before reuse.
var arenaPool = sync.Pool{
	New: func() any { return zalloc.NewArena(zalloc.Heap{}, 64*1024) }, // 64 KiB chunks
}

// HandleFrame dispatches one inbound request frame.
// Protocol errors travel in the payload Result code.
func (s *Server) HandleFrame(src ads.Addr, hdr ads.Header, payload []byte) (ads.Header, []byte, error) {
	a := arenaPool.Get().(*zalloc.Arena)
	a.Reset()
	respPayload := s.dispatch(a, src, hdr.CmdId, payload)
	out := make([]byte, len(respPayload))
	copy(out, respPayload)
	arenaPool.Put(a)
	return responseHeader(hdr, out), out, nil
}

// dispatch routes one request frame by cmdId.
// Unknown cmds answer ErrServiceNotSupported.
func (s *Server) dispatch(a *zalloc.Arena, src ads.Addr, cmdId uint16, payload []byte) []byte {
	switch cmdId {
	case ads.CmdReadDeviceInfo:
		return s.deviceInfoPayload()
	case ads.CmdRead:
		return s.handleRead(a, payload)
	case ads.CmdWrite:
		return s.handleWrite(a, payload)
	case ads.CmdReadState:
		return s.handleReadState(a)
	case ads.CmdWriteControl:
		return s.handleWriteControl(a, payload)
	case ads.CmdReadWrite:
		return s.handleReadWrite(a, payload)
	case ads.CmdAddDevNote:
		return s.handleAddDevNote(a, src, payload)
	case ads.CmdDelDevNote:
		return s.handleDelDevNote(a, payload)
	default:
		return resultPayload(a, uint32(ads.ErrServiceNotSupported.Code))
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
