package server

import (
	"fmt"
	"net"
	"sync/atomic"

	"github.com/PeterZerlauth/TwinCAT/ads"
	zalloc "github.com/PeterZerlauth/TwinCAT/server/internal_zalloc"
)

// registerInvokeID supplies invoke ids for registration requests. The
// header contract forbids 0 (ads/header.go), and each Register call sends
// exactly one request, so a process-wide counter is enough.
var registerInvokeID atomic.Uint32

// Register binds the server's AMS port (the one NewServer was constructed
// with) to conn by sending CmdRegisterPort to the router at the other end
// (roadmap S5): the router binds port to this conn and replies
// ResultResponse. On success the server's state flips CONFIG → RUN and
// conn becomes the port's handler — inbound request frames for port arrive
// on it and must be answered (Serve does that) — and the router's NetId is
// learned from the response header (the router stamps its own NetId as
// SourceNetId, router register.go writeResponse) and recorded as the
// server's known router identity. On conn close the router releases the
// binding.
//
// The request's NetId field is informational — the router binds local
// ports under its own NetId regardless (router/register.go registerPort)
// — so Register needs no router identity up front; the caller only has to
// know where to dial.
//
// The port must be non-zero and a server port outside the router-allocated
// client pool (30000–30127); the router rejects taken or client-pool
// ports (ErrPortAlreadyInUse), so no validation is duplicated here.
//
// The caller owns the connection: Register sets no deadlines and never
// closes conn. Call it once per conn, before Serve (Start does exactly
// that).
func (s *Server) Register(conn net.Conn) error {
	s.mu.Lock()
	port := s.port
	s.mu.Unlock()
	if port == 0 {
		return fmt.Errorf("server: Register: no AMS port (NewServer(name, port) sets it)")
	}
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
// One Serve per Server at a time: a second concurrent call is rejected
// with an error (S-H2). connW doubles as the "serving" flag — only Serve
// sets it and stopNotifications clears it — so after the first Serve
// returns, the Server may be served again on a new conn.
//
// Serve registers conn as the server's push channel (connW,
// notification.go) before reading: from here on, every frame written to
// conn — Serve's responses and the notification tickers' pushes —
// serializes through connW's mutex, so frames never interleave. Response
// frames arriving on the conn are ignored; the server sends no requests.
//
// On exit Serve tears the whole notification registry down (stop-
// Notifications): the conn is gone, pushes can no longer reach any client,
// and later ADDs must fail with ErrNotifyClientUnknown instead of writing
// into a dead conn. Cycle tickers are the only goroutines Serve starts,
// indirectly, through the notifications it serves (roadmap concurrency
// model's sole exception).
func (s *Server) Serve(conn net.Conn) error {
	s.notifyMu.Lock()
	if s.connW != nil {
		s.notifyMu.Unlock()
		return fmt.Errorf("server: Serve: already serving on another connection")
	}
	s.connW = &connWriter{conn: conn}
	s.notifyMu.Unlock()
	defer s.stopNotifications()

	// One arena per Serve goroutine: this loop is the arena's only user, so
	// dispatch allocates from it lock-free, and the Reset at the top of each
	// iteration frees the previous response's buffers at once — safe because
	// writeResponse below has finished with them by then. The public
	// HandleFrame (router in-process path, tests) uses arenaPool instead and
	// copies payloads out; Serve's dedicated arena avoids both the pool
	// round-trip and the copy on the hot path.
	a := zalloc.NewArena(zalloc.Heap{}, 64*1024) // 64 KiB chunks
	defer a.Deinit()

	for {
		hdr, payload, err := ads.DecodeFrame(conn)
		if err != nil {
			return err
		}
		if hdr.StateFlags == ads.StateFlagResponse {
			continue
		}
		a.Reset()
		respPayload := s.dispatch(a,
			ads.Addr{NetId: hdr.SourceNetId, Port: hdr.SourcePort}, hdr.CmdId, payload)
		respHdr := responseHeader(hdr, respPayload)
		// dispatch has no Go-error path in v1 — protocol failures travel in
		// the payload Result (handler.go) — so there is no error to lift into
		// the header ErrorCode the way HandleFrame's contract allows.
		// Responses go through connW like every other frame on the conn,
		// serialized against the notification pushes.
		if err := s.writeResponse(respHdr, respPayload); err != nil {
			return err
		}
	}
}

// writeResponse writes one response frame through the registered
// connWriter. A nil connW means Serve's teardown already ran (stop-
// Notifications) — the conn is dying, so the frame is dropped and the
// read loop's next DecodeFrame will surface the error.
func (s *Server) writeResponse(hdr ads.Header, payload []byte) error {
	s.notifyMu.Lock()
	w := s.connW
	s.notifyMu.Unlock()
	if w == nil {
		return nil
	}
	return w.write(hdr, payload)
}
