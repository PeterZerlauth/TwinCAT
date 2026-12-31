package router

import (
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// dialTimeout bounds the TLS connect-info exchange.
// The TCP/TLS connect phase uses dialConnectTimeout.
var dialTimeout = 10 * time.Second

// dialConnectTimeout bounds only the TCP/TLS connect
// phase, staying under the client's 5s default so a
// blackhole dial fails with a precise AMS code in time.
var dialConnectTimeout = 4 * time.Second

// maxConnMisses is the consecutive pending timeouts
// that evict a route conn; any received frame resets
// the counter.
const maxConnMisses = 3

// route is one route-table entry: the path to a
// remote router. The conn is dialed lazily.
type route struct {
	netId          ads.NetId  // remote NetId
	gateway        string     // host or host:port of the remote router
	tls            *TlsConfig // nil for plain TCP, non-nil for TLS (Secure ADS)
	unidirectional bool       // send-only: refuse inbound requests

	mu      sync.Mutex
	conn    *amsConn // nil until connected
	refs    int
	dialing bool
	dialCh  chan struct{} // closed when an in-flight dial finishes
	dialErr error         // last dial failure, shared with waiters
	closed  bool          // set by close(): no further dials are stored

	owner *Router
}

// AddRoute registers a route to the remote NetId via
// a gateway; dial failures are not fatal.
func (r *Router) AddRoute(netId ads.NetId, gateway string) error {
	return r.AddRouteWithTLS(netId, gateway, nil)
}

// AddRouteWithTLS registers a route with optional
// TLS; dial failures are not fatal.
func (r *Router) AddRouteWithTLS(netId ads.NetId, gateway string, tlsConfig *TlsConfig) error {
	return r.addRoute(netId, gateway, tlsConfig, false)
}

// AddRouteUnidirectional registers a send-only route:
// inbound ADS requests over it are refused.
func (r *Router) AddRouteUnidirectional(netId ads.NetId, gateway string, tlsConfig *TlsConfig) error {
	return r.addRoute(netId, gateway, tlsConfig, true)
}

// addRoute registers a route; dial failures are
// not fatal.
func (r *Router) addRoute(netId ads.NetId, gateway string, tlsConfig *TlsConfig, unidirectional bool) error {
	// Secure routes default to the TLS port (AdsLib
	// GatewayConfig rule); plain routes to 48898.
	defaultPort := DefaultTcpPort
	if tlsConfig != nil {
		defaultPort = DefaultTlsPort
	}
	gw := normalizeGateway(gateway, defaultPort)
	r.mu.Lock()
	rt, ok := r.routes[netId]
	if !ok {
		rt = &route{
			netId:          netId,
			gateway:        gw,
			tls:            tlsConfig,
			unidirectional: unidirectional,
			owner:          r,
		}
		r.routes[netId] = rt
		rt.refs = 1
	} else {
		// Re-pointing an existing route is an error; the
		// old route must be deleted first.
		if rt.gateway != gw {
			r.mu.Unlock()
			return fmt.Errorf("route to %v already exists via %s (delete the old route first)", netId, rt.gateway)
		}
		// TLS config must match if both are set.
		if (rt.tls == nil) != (tlsConfig == nil) {
			r.mu.Unlock()
			return fmt.Errorf("route to %v already exists with different TLS configuration (delete the old route first)", netId)
		}
		if rt.unidirectional != unidirectional {
			r.mu.Unlock()
			return fmt.Errorf("route to %v already exists with different Unidirectional configuration (delete the old route first)", netId)
		}
		rt.refs++
	}
	r.mu.Unlock()

	_, err := rt.ensureConn()
	return err
}

// DeleteRoute decrements the route's refcount; the
// last user closes and removes the route.
func (r *Router) DeleteRoute(netId ads.NetId) error {
	r.mu.Lock()
	rt, ok := r.routes[netId]
	if !ok {
		r.mu.Unlock()
		return ads.ErrMissingRoute
	}
	rt.refs--
	if rt.refs > 0 {
		r.mu.Unlock()
		return nil
	}
	delete(r.routes, netId)
	r.mu.Unlock()

	rt.close()
	return nil
}

// routeFor looks up a registered route.
func (r *Router) routeFor(netId ads.NetId) (*route, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rt, ok := r.routes[netId]
	if !ok {
		return nil, ads.ErrMissingRoute
	}
	return rt, nil
}

// ensureConn returns the route's live conn,
// dialing if needed. Concurrent callers wait on the
// in-flight dial and share its outcome rather than
// stacking their own dials.
func (rt *route) ensureConn() (*amsConn, error) {
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		return nil, ads.ErrMissingRoute
	}
	if rt.conn != nil {
		c := rt.conn
		rt.mu.Unlock()
		return c, nil
	}
	if rt.dialing {
		return rt.awaitDial()
	}
	rt.dialing = true
	rt.dialCh = make(chan struct{})
	rt.mu.Unlock()

	conn, err := rt.dial()
	rt.mu.Lock()
	rt.dialing = false
	if err == nil && rt.closed {
		// Route closed mid-dial: drop the orphaned conn
		// so it can't outlive the route.
		close(rt.dialCh)
		rt.mu.Unlock()
		_ = conn.Close()
		return nil, ads.ErrMissingRoute
	}
	if err == nil {
		rt.conn = conn
		rt.dialErr = nil
		close(rt.dialCh)
		rt.mu.Unlock()
		go rt.readLoop()
		return conn, nil
	}
	// Dial failed: record the error before waking waiters
	// so they inherit it instead of stacking a new dial.
	rt.dialErr = err
	close(rt.dialCh)
	rt.mu.Unlock()
	return nil, err
}

// awaitDial waits for the in-flight dial and returns
// its outcome. Called with rt.mu held; the lock is
// released before blocking and re-acquired after.
func (rt *route) awaitDial() (*amsConn, error) {
	ch := rt.dialCh
	rt.mu.Unlock()
	select {
	case <-ch:
	case <-time.After(dialTimeout + 5*time.Second):
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed {
		return nil, ads.ErrMissingRoute
	}
	if rt.conn != nil {
		return rt.conn, nil
	}
	if rt.dialErr != nil {
		return nil, rt.dialErr
	}
	return nil, ads.ErrMissingRoute
}

// dialError marks a route connection failure so
// dispatch can map it to a precise AMS error code.
type dialError struct {
	err error
	tls bool // true when the route is a TLS route
}

func (e *dialError) Error() string { return e.err.Error() }
func (e *dialError) Unwrap() error { return e.err }

// dial opens the connection to the remote router
// (plain or TLS).
func (rt *route) dial() (*amsConn, error) {
	if rt.tls != nil {
		c, err := rt.dialTLS()
		if err != nil {
			return nil, &dialError{err: err, tls: true}
		}
		return c, nil
	}

	c, err := net.DialTimeout("tcp", rt.gateway, dialConnectTimeout)
	if err != nil {
		return nil, &dialError{err: err}
	}
	return &amsConn{Conn: c, isRoute: true, sendOnly: rt.unidirectional}, nil
}

// dialTLS dials the remote router over TLS and runs
// the TlsConnectInfo exchange.
func (rt *route) dialTLS() (*amsConn, error) {
	tlsCfg, err := rt.tls.TLSPolicy()
	if err != nil {
		return nil, fmt.Errorf("tls config: %w", err)
	}

	// Dial with TLS; the peer certificate is verified
	// during the handshake (pin or CA chain, per mode).
	// The connect phase stays under the client deadline.
	tlsConn, err := tls.DialWithDialer(&net.Dialer{Timeout: dialConnectTimeout}, "tcp", rt.gateway, tlsCfg)
	if err != nil {
		return nil, fmt.Errorf("tls dial: %w", err)
	}

	// Bound the connect-info exchange so a stalled
	// peer cannot wedge the route forever.
	_ = tlsConn.SetDeadline(time.Now().Add(dialTimeout))
	if err := exchangeTlsConnectInfo(tlsConn, rt.owner.netId, rt.tls); err != nil {
		_ = tlsConn.Close()
		return nil, err
	}
	// AMS traffic itself is unbounded; clear the deadline.
	_ = tlsConn.SetDeadline(time.Time{})

	return &amsConn{Conn: tlsConn, isRoute: true, isTLS: true, sendOnly: rt.unidirectional}, nil
}

// exchangeTlsConnectInfo sends the client request and
// validates the server response.
func exchangeTlsConnectInfo(conn net.Conn, localNetId ads.NetId, cfg *TlsConfig) error {
	req := ads.TlsConnectInfo{
		NetId:    localNetId,
		Hostname: cfg.Hostname,
	}
	if req.Hostname == "" {
		h, err := os.Hostname()
		if err != nil {
			h = ""
		}
		req.Hostname = h
	}
	if cfg.Mode == modeSelfSigned {
		req.Flags |= ads.FlagSelfSigned
	}
	if cfg.Username != "" || cfg.Password != "" {
		req.Flags |= ads.FlagAddRemote | ads.FlagIPAddress | ads.FlagIgnoreCn | ads.FlagForcePwdChk
		req.Username = cfg.Username
		req.Password = cfg.Password
	}

	if _, err := conn.Write(req.Encode()); err != nil {
		return fmt.Errorf("write tls connect info: %w", err)
	}

	// Read the length-prefixed response.
	var lenBuf [2]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		return fmt.Errorf("read tls connect info length: %w", err)
	}
	totalLen := int(binary.LittleEndian.Uint16(lenBuf[:]))
	if totalLen < 64 {
		return fmt.Errorf("tls connect info response too short: %d", totalLen)
	}
	rest := make([]byte, totalLen-2)
	if _, err := io.ReadFull(conn, rest); err != nil {
		return fmt.Errorf("read tls connect info body: %w", err)
	}
	resp, err := ads.DecodeTlsConnectInfo(append(lenBuf[:], rest...))
	if err != nil {
		return fmt.Errorf("decode tls connect info response: %w", err)
	}

	if resp.Error != ads.TlsErrNone {
		return fmt.Errorf("tls connect info refused: error code %d", resp.Error)
	}
	if resp.Flags&ads.FlagResponse == 0 {
		return errors.New("tls connect info response missing FLAG_RESPONSE")
	}
	if resp.Flags&ads.FlagAmsAllowed == 0 {
		return errors.New("tls connect info response missing FLAG_AMS_ALLOWED")
	}
	return nil
}

// evictConn closes c if it is still the route's live
// conn, so the next request dials fresh.
func (rt *route) evictConn(c *amsConn) {
	rt.mu.Lock()
	if rt.conn != c {
		rt.mu.Unlock()
		return // already replaced or closed
	}
	rt.conn = nil
	rt.mu.Unlock()
	rt.owner.log.Warn("route evicted unresponsive conn",
		"netid", rt.netId.String(), "misses", c.misses.Load())
	_ = c.Close()
}

// close closes the route's connection and marks
// it closed so no new conn is stored.
func (rt *route) close() {
	rt.mu.Lock()
	rt.closed = true
	c := rt.conn
	rt.conn = nil
	rt.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

// readLoop reads frames from the remote router and
// feeds them into the unified frame handling.
func (rt *route) readLoop() {
	rt.mu.Lock()
	c := rt.conn
	rt.mu.Unlock()
	if c == nil {
		return
	}
	if c.isTLS {
		rt.owner.readFramesSecure(c)
	} else {
		rt.owner.readFrames(c, c)
	}

	rt.mu.Lock()
	if rt.conn == c {
		rt.conn = nil
	}
	rt.mu.Unlock()
	_ = c.Close()

	// The conn died: in-flight requests can never
	// complete, so answer them with an error.
	if n := rt.owner.failPendingOnConn(c, ads.ErrHostUnreachable); n > 0 {
		rt.owner.log.Warn("route conn lost with requests in flight",
			"netid", rt.netId.String(), "requests", n)
	}
}

// normalizeGateway appends the default port when the
// address carries none.
func normalizeGateway(addr string, defaultPort int) string {
	if _, _, err := net.SplitHostPort(addr); err == nil {
		return addr // already host:port or [v6]:port
	}
	host := strings.TrimPrefix(addr, "[")
	host = strings.TrimSuffix(host, "]")
	return net.JoinHostPort(host, strconv.Itoa(defaultPort))
}
