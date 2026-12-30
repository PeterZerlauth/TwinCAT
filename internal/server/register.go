package server

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"sync/atomic"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

// registerInvokeID supplies registration invoke ids;
// the header contract forbids invoke id 0.
var registerInvokeID atomic.Uint32

// Register binds the server's AMS port to conn by
// sending CmdRegisterPort; success flips state to RUN.
func (s *Server) Register(conn net.Conn) error {
	s.mu.Lock()
	port := s.port
	s.mu.Unlock()
	if port == 0 {
		return errors.New("server: Register: no AMS port (NewServer(name, port) sets it)")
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
	// Dual-channel status: the header ErrorCode wins,
	// else the payload Result (ads A3 rule).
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

// Serve reads request frames from conn and answers
// each via HandleFrame; blocks until the conn fails.
func (s *Server) Serve(conn net.Conn) error {
	// Disable Nagle, as the AdsLib reference does.
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	s.notifyMu.Lock()
	if s.connW != nil {
		s.notifyMu.Unlock()
		return errors.New("server: Serve: already serving on another connection")
	}
	s.connW = &connWriter{conn: conn}
	s.notifyMu.Unlock()
	defer s.stopNotifications()

	// bufio coalesces fragmented reads: one syscall per
	// buffered read burst instead of three per frame.
	br := bufio.NewReader(conn)
	for {
		hdr, payload, err := ads.DecodeFrame(br)
		if err != nil {
			return err
		}
		if hdr.StateFlags == ads.StateFlagResponse {
			continue
		}
		respPayload := s.dispatch(
			ads.Addr{NetId: hdr.SourceNetId, Port: hdr.SourcePort}, hdr.CmdId, payload)
		respHdr := responseHeader(hdr, respPayload)
		// dispatch has no Go-error path: failures travel
		// in the payload Result, not a Go error.
		if err := s.writeResponse(respHdr, respPayload); err != nil {
			return err
		}
	}
}

// writeResponse writes one response frame through the
// connWriter, dropping the frame if teardown ran.
func (s *Server) writeResponse(hdr ads.Header, payload []byte) error {
	s.notifyMu.Lock()
	w := s.connW
	s.notifyMu.Unlock()
	if w == nil {
		return nil
	}
	return w.write(hdr, payload)
}
