package server

import (
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
)

const (
	// dialTimeout bounds the TCP dial to the router so a
	// missing router fails fast, not wedging startup.
	dialTimeout = 5 * time.Second

	// registerTimeout bounds the registration exchange;
	// an unresponsive router cannot hang startup.
	registerTimeout = 10 * time.Second
)

// defaultRouterAddr is the local AMS router's address;
// the server never connects anywhere else.
func defaultRouterAddr() string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(ads.DefaultRouterPort))
}

// Start dials the local router, registers the port
// and serves until the conn dies or Stop closes it.
func (s *Server) Start() error {
	return s.StartWithRouter(defaultRouterAddr())
}

// StartWithRouter is Start with an explicit router
// address (host:port), not the server's own port.
func (s *Server) StartWithRouter(routerAddr string) error {
	// Consume a Stop that raced this Start: a stale
	// stopped flag must not kill a fresh lifecycle.
	s.startMu.Lock()
	s.stopped = false
	s.startMu.Unlock()

	conn, err := net.DialTimeout("tcp", routerAddr, dialTimeout)
	if err != nil {
		return fmt.Errorf("dial router %s: %w", routerAddr, err)
	}

	// Stop may have landed while the dial was in flight:
	// close the conn; report it closed, do not serve.
	s.startMu.Lock()
	if s.stopped {
		s.stopped = false
		s.startMu.Unlock()
		_ = conn.Close()
		return fmt.Errorf("server: Start: stopped before serving: %w", net.ErrClosed)
	}
	s.routerConn = conn
	s.startMu.Unlock()

	// Bound the registration exchange; serving runs
	// with no deadline. Register must finish before Serve.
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

	// Serve blocks for the rest of the lifecycle;
	// Stop (or peer death) ends it; the conn closes.
	err = s.Serve(conn)
	s.abortStart(conn)
	return err
}

// Stop closes the router conn; safe before, during
// or after Start; unblocks Start's serving phase.
func (s *Server) Stop() {
	s.startMu.Lock()
	s.stopped = true
	conn := s.routerConn
	s.routerConn = nil
	s.startMu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

// abortStart closes conn and drops it from state
// unless a Stop already replaced it.
func (s *Server) abortStart(conn net.Conn) {
	_ = conn.Close()
	s.startMu.Lock()
	if s.routerConn == conn {
		s.routerConn = nil
	}
	s.startMu.Unlock()
}
