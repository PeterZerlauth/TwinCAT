package server

import (
	"fmt"
	"net"
	"sync/atomic"

	"github.com/PeterZerlauth/Beckhoff/ads"
)

// registerInvokeID supplies invoke ids for registration requests. The
// header contract forbids 0 (ads/header.go), and each Register call sends
// exactly one request, so a process-wide counter is enough.
var registerInvokeID atomic.Uint32

// Register binds the server's AMS port to conn by sending CmdRegisterPort
// to the router at the other end (roadmap S5): the router binds port to
// this conn and replies ResultResponse. On success the server's state
// flips CONFIG → RUN and conn becomes the port's handler — inbound request
// frames for port arrive on it and must be answered (Serve does that) —
// and the router's NetId is learned from the response header (the router
// stamps its own NetId as SourceNetId, router register.go writeResponse)
// and recorded as the server's known router identity. On conn close the
// router releases the binding.
//
// The request's NetId field is informational — the router binds local
// ports under its own NetId regardless (router/register.go registerPort)
// — so Register needs no router identity up front; the caller only has to
// know where to dial.
//
// port must be a server port outside the router-allocated client pool
// (30000–30127); the router rejects taken or client-pool ports
// (ErrPortAlreadyInUse), so no validation is duplicated here. Port 0 in a
// register request means "register a client" at the router (router R6) —
// not what Register does, so callers always pass a real server port.
//
// The caller owns the connection: Register sets no deadlines and never
// closes conn. Call it once per conn, before Serve.
func (s *Server) Register(conn net.Conn, port uint16) error {
	payload := ads.RegisterPortRequest{Port: port}.Encode()
	hdr := ads.Header{
		CmdId:      ads.CmdRegisterPort,
		StateFlags: ads.StateFlagRequest,
		InvokeId:   registerInvokeID.Add(1),
		Length:     uint32(len(payload)), // EncodeFrame does not rewrite it
	}
	if _, err := conn.Write(ads.EncodeFrame(hdr, payload)); err != nil {
		return fmt.Errorf("server: register: write request: %w", err)
	}

	respHdr, respPayload, err := ads.DecodeFrame(conn)
	if err != nil {
		return fmt.Errorf("server: register: read response: %w", err)
	}
	if respHdr.CmdId != hdr.CmdId || respHdr.InvokeId != hdr.InvokeId ||
		respHdr.StateFlags != ads.StateFlagResponse {
		return fmt.Errorf("server: register: unexpected response: cmdId 0x%04X invoke %d state 0x%04X",
			respHdr.CmdId, respHdr.InvokeId, respHdr.StateFlags)
	}
	// Dual-channel status: the router carries the result in the header's
	// ErrorCode and in the payload Result (router/register.go
	// writeResponse); the header code wins, else the payload code (ads
	// A3 rule — the C++ client checks the header first).
	if respHdr.ErrorCode != 0 {
		return &ads.Error{Code: respHdr.ErrorCode, Op: "register port"}
	}
	rr, err := ads.ParseResultResponse(respPayload)
	if err != nil {
		return fmt.Errorf("server: register: parse response: %w", err)
	}
	if rr.Result != 0 {
		return &ads.Error{Code: rr.Result, Op: "register port"}
	}

	s.mu.Lock()
	s.port = port
	s.netId = respHdr.SourceNetId // the router stamps its own NetId
	s.mu.Unlock()
	s.markRegistered()
	return nil
}

// Serve reads request frames from conn, answers each via HandleFrame, and
// writes the response back on the same conn. It blocks until the
// connection fails and returns the read error — io.EOF when the peer
// closes cleanly — so the caller owns the lifecycle: dial, Register,
// Serve, close when Serve returns (roadmap S5).
//
// One Serve call per conn, one frame at a time: no goroutines and no
// write lock needed (roadmap concurrency model). Response frames on the
// conn are ignored — the server sends no requests in v1 (device
// notifications are phase 2).
func (s *Server) Serve(conn net.Conn) error {
	for {
		hdr, payload, err := ads.DecodeFrame(conn)
		if err != nil {
			return err
		}
		if hdr.StateFlags == ads.StateFlagResponse {
			continue
		}
		respHdr, respPayload, herr := s.HandleFrame(
			ads.Addr{NetId: hdr.SourceNetId, Port: hdr.SourcePort}, hdr, payload)
		if herr != nil {
			// Unreachable in v1 — HandleFrame answers every protocol
			// failure in the payload Result (handler.go) — but mirror
			// the router's in-process path: lift a Go error into the
			// header ErrorCode so a future erroring handler cannot
			// silently look like success.
			respHdr.ErrorCode = errorCode(herr)
		}
		if _, err := conn.Write(ads.EncodeFrame(respHdr, respPayload)); err != nil {
			return err
		}
	}
}
