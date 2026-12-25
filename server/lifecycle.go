package server

import (
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

const (
	// dialTimeout bounds the TCP dial to the router: a router that is not
	// running must fail fast, not wedge startup.
	dialTimeout = 5 * time.Second

	// registerTimeout bounds the registration exchange: a router that
	// accepts the TCP conn but never replies must not wedge startup
	// either. Serving itself is long-lived and gets no deadline — a peer
	// death surfaces as EOF/reset on the conn.
	registerTimeout = 10 * time.Second
)

// defaultRouterAddr is the TCP address of the AMS router on this machine;
// the server never connects anywhere else (decision 2026-12-22:
// multi-host routing is the router's job; ads.DefaultRouterPort is 48898).
func defaultRouterAddr() string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(ads.DefaultRouterPort))
}

// Start dials the default localhost router (127.0.0.1:48898), registers
// the server's port and serves until the conn dies or Stop closes it
// (roadmap S7). It blocks for the whole serving lifetime and returns the
// conn's exit error as-is — a clean peer close (io.EOF) is not rewritten
// here; the clean-exit mapping belongs to the caller (cmd/adsserver's
// serveDone). Dial and registration failures return immediately, each
// bounded (dialTimeout, registerTimeout) so a missing or wedged router
// fails fast instead of hanging.
//
// One Start runs per Server at a time: a second concurrent Start fails at
// registration (the router rejects the port as taken) or at Serve (the
// already-serving guard). Stop is safe before, during or after Start.
func (s *Server) Start() error {
	return s.StartWithRouter(defaultRouterAddr())
}

// StartWithRouter is Start against an explicit router address — for tests
// running an in-process router on a random port, and for callers whose
// router is not the localhost one.
//
// routerAddr is the router's TCP address (host:port, e.g. 127.0.0.1:48898),
// not the server's own AMS port.
func (s *Server) StartWithRouter(routerAddr string) error {
	// Consume a Stop that arrived before this Start (the restart case):
	// a stale stopped flag must not kill a fresh lifecycle.
	s.startMu.Lock()
	s.stopped = false
	s.startMu.Unlock()

	conn, err := net.DialTimeout("tcp", routerAddr, dialTimeout)
	if err != nil {
		return fmt.Errorf("dial router %s: %w", routerAddr, err)
	}

	// Stop may have landed while the dial was in flight: don't leak the
	// conn or serve into a stopped lifecycle — report the closed conn.
	s.startMu.Lock()
	if s.stopped {
		s.stopped = false
		s.startMu.Unlock()
		conn.Close()
		return fmt.Errorf("server: Start: stopped before serving: %w", net.ErrClosed)
	}
	s.routerConn = conn
	s.startMu.Unlock()

	// Bound the registration exchange; serving then runs without a
	// deadline. Register must complete before Serve on the same conn
	// (roadmap S5 ordering): both read the conn, and a concurrent Serve
	// would steal the router's registration response.
	if err := conn.SetDeadline(time.Now().Add(registerTimeout)); err != nil {
		s.abortStart(conn)
		return fmt.Errorf("set register deadline: %w", err)
	}
	if err := s.Register(conn); err != nil {
		s.abortStart(conn)
		return err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		s.abortStart(conn)
		return fmt.Errorf("clear register deadline: %w", err)
	}

	// Serve blocks for the rest of the lifecycle; Stop (or peer death)
	// ends it and the conn is closed on the way out either way.
	err = s.Serve(conn)
	s.abortStart(conn)
	return err
}

// Stop closes the router conn, unblocking Start's serving phase (Serve
// returns net.ErrClosed). It is safe to call before Start — a Start whose
// dial is in flight (or not yet started) notices the stop and returns an
// error wrapping net.ErrClosed instead of serving — and after serving has
// ended, where it only records the stop.
func (s *Server) Stop() {
	s.startMu.Lock()
	s.stopped = true
	conn := s.routerConn
	s.routerConn = nil
	s.startMu.Unlock()
	if conn != nil {
		conn.Close()
	}
}

// abortStart closes conn and drops it from the lifecycle state unless a
// Stop already did (the identity comparison leaves a conn replaced by a
// later Start alone). Every Start exit path goes through it: the serve
// conn must never outlive the call that owns it.
func (s *Server) abortStart(conn net.Conn) {
	conn.Close()
	s.startMu.Lock()
	if s.routerConn == conn {
		s.routerConn = nil
	}
	s.startMu.Unlock()
}
