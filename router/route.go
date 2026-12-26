package router

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// dialTimeout bounds a single attempt to connect to a remote router.
const dialTimeout = 10 * time.Second

// route is one entry of the route table: the path to a remote router.
// The connection is dialed lazily (first use) and re-dialed if it drops;
// refs mirrors the C++ mapping refcount semantics.
type route struct {
	netId   ads.NetId  // remote NetId
	gateway string     // host or host:port of the remote router
	tls     *TlsConfig // nil for plain TCP, non-nil for TLS (Secure ADS)

	mu      sync.Mutex
	conn    *amsConn // nil until connected
	refs    int
	dialing bool
	dialCh  chan struct{} // closed when an in-flight dial finishes
	closed  bool          // set by close(): no further dials are stored

	owner *Router
}

// AddRoute registers (or reuses) a route to the remote NetId via gateway
// ("host" or "host:port"; default port 48898). An existing route's refcount
// is incremented. The dial is attempted but a failure is not fatal: the
// route stays registered and the dispatcher re-dials on first use.
func (r *Router) AddRoute(netId ads.NetId, gateway string) error {
	return r.AddRouteWithTLS(netId, gateway, nil)
}

// AddRouteWithTLS registers (or reuses) a route to the remote NetId via gateway
// with optional TLS configuration. If tlsConfig is nil, the route uses plain TCP.
// If tlsConfig is non-nil, the route uses TLS (Secure ADS). The dial is attempted
// but a failure is not fatal: the route stays registered and the dispatcher
// re-dials on first use.
func (r *Router) AddRouteWithTLS(netId ads.NetId, gateway string, tlsConfig *TlsConfig) error {
	gw := normalizeGateway(gateway)
	r.mu.Lock()
	rt, ok := r.routes[netId]
	if !ok {
		rt = &route{
			netId:   netId,
			gateway: gw,
			tls:     tlsConfig,
			owner:   r,
		}
		r.routes[netId] = rt
		rt.refs = 1
	} else {
		// Match C++ AmsRouter::AddRoute (AmsRouter.cpp): re-adding a route
		// that already points at a different gateway is an error — the old
		// route has to be deleted first — not a silent re-point.
		if rt.gateway != gw {
			r.mu.Unlock()
			return fmt.Errorf("route to %v already exists via %s (delete the old route first)", netId, rt.gateway)
		}
		// TLS config must match if both are set.
		if (rt.tls == nil) != (tlsConfig == nil) {
			r.mu.Unlock()
			return fmt.Errorf("route to %v already exists with different TLS configuration (delete the old route first)", netId)
		}
		rt.refs++
	}
	r.mu.Unlock()

	_, err := rt.ensureConn()
	return err
}

// DelRoute decrements the route's refcount; the last user closes the
// connection and removes the route.
func (r *Router) DelRoute(netId ads.NetId) error {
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

// ensureConn returns the route's live connection, dialing if necessary.
// Concurrent callers wait for an in-flight dial (C++ m_ConnectionAttempt
// guard) instead of dialing twice.
func (rt *route) ensureConn() (*amsConn, error) {
	for attempt := 0; attempt < 2; attempt++ {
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
			ch := rt.dialCh
			rt.mu.Unlock()
			select {
			case <-ch:
			case <-time.After(dialTimeout + 5*time.Second):
			}
			continue
		}
		rt.dialing = true
		rt.dialCh = make(chan struct{})
		rt.mu.Unlock()

		conn, err := rt.dial()
		rt.mu.Lock()
		rt.dialing = false
		close(rt.dialCh)
		if err == nil {
			if rt.closed {
				// DelRoute ran while this dial was in flight: drop the
				// orphaned conn instead of storing it, so its readLoop
				// can never outlive the route (conn leak fix).
				rt.mu.Unlock()
				conn.Close()
				return nil, ads.ErrMissingRoute
			}
			rt.conn = conn
			go rt.readLoop()
		}
		rt.mu.Unlock()

		if err != nil {
			return nil, err
		}
	}
	return nil, ads.ErrMissingRoute
}

// dial opens the TCP connection to the remote router (plain or TLS).
func (rt *route) dial() (*amsConn, error) {
	if rt.tls != nil {
		return rt.dialTLS()
	}

	c, err := net.DialTimeout("tcp", rt.gateway, dialTimeout)
	if err != nil {
		return nil, err
	}
	return &amsConn{Conn: c, isRoute: true}, nil
}

// dialTLS opens a TLS connection to the remote router and performs the
// TlsConnectInfo exchange (Secure ADS S1).
func (rt *route) dialTLS() (*amsConn, error) {
	tlsCfg, err := rt.tls.TLSPolicy()
	if err != nil {
		return nil, fmt.Errorf("tls config: %w", err)
	}

	// Dial with TLS.
	tlsConn, err := tls.DialWithDialer(&net.Dialer{Timeout: dialTimeout}, "tcp", rt.gateway, tlsCfg)
	if err != nil {
		return nil, fmt.Errorf("tls dial: %w", err)
	}

	// For SelfSigned mode, verify fingerprint post-handshake.
	if rt.tls.Mode == "SelfSigned" {
		if len(tlsConn.ConnectionState().PeerCertificates) == 0 {
			tlsConn.Close()
			return nil, fmt.Errorf("self-signed mode: no peer certificate")
		}

		peerCert := tlsConn.ConnectionState().PeerCertificates[0]

		// Compute SHA-256 fingerprint of the peer certificate.
		fingerprint := sha256.Sum256(peerCert.Raw)
		fingerprintHex := fmt.Sprintf("%x", fingerprint)

		match, err := ads.FingerprintMatches(fingerprint[:], rt.tls.Fingerprint)
		if err != nil {
			tlsConn.Close()
			return nil, fmt.Errorf("fingerprint comparison: %w", err)
		}
		if !match {
			tlsConn.Close()
			return nil, fmt.Errorf("fingerprint mismatch: got %s, want %s", fingerprintHex, rt.tls.Fingerprint)
		}
	}

	// Perform the TlsConnectInfo handshake (client half, SECURE_ADS_SPEC.md §3).
	if err := exchangeTlsConnectInfo(tlsConn, rt.owner.netId, rt.tls); err != nil {
		tlsConn.Close()
		return nil, err
	}

	return &amsConn{Conn: tlsConn, isRoute: true, isTLS: true}, nil
}

// exchangeTlsConnectInfo sends the client TlsConnectInfo request over the
// TLS connection and reads/validates the server response (SECURE_ADS_SPEC.md §3).
//
// Request construction: version=1 (set by Encode), netId=local router NetId,
// hostname=configured or the OS hostname. SELF_SIGNED mode sets FLAG_SELF_SIGNED;
// credentials additionally set FLAG_ADD_REMOTE|FLAG_IP_ADDR|FLAG_IGNORE_CN|
// FLAG_FORCE_PWD_CHECK and append username/password.
//
// Response validation: FLAG_RESPONSE and FLAG_AMS_ALLOWED must be set and the
// error code must be 0; trailing bytes are discarded by the decoder.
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
	if cfg.Mode == "SelfSigned" {
		req.Flags |= ads.FlagSelfSigned
	}
	if cfg.Username != "" || cfg.Password != "" {
		req.Flags |= ads.FlagAddRemote | ads.FlagIPAddr | ads.FlagIgnoreCn | ads.FlagForcePwdChk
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
		return fmt.Errorf("tls connect info response missing FLAG_RESPONSE")
	}
	if resp.Flags&ads.FlagAmsAllowed == 0 {
		return fmt.Errorf("tls connect info response missing FLAG_AMS_ALLOWED")
	}
	return nil
}

// close terminates the route's connection, if any, and marks the route
// closed so a concurrent or later ensureConn can never store a new one.
func (rt *route) close() {
	rt.mu.Lock()
	rt.closed = true
	c := rt.conn
	rt.conn = nil
	rt.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

// readLoop is the server-side twin of AmsConnection's receiver: it reads
// frames from the remote router and feeds them through the same unified
// handling as inbound conns (responses go back to the local client conns
// via the pending table; requests addressed to local ports are dispatched).
// When the connection drops the route is marked disconnected so the next
// dispatch re-dials.
//
// A TLS route conn (Secure ADS) carries headerless AoE frames — the peer's
// writeFrame already picks EncodeFrameSecure for isTLS conns — so the loop
// must decode with readFramesSecure, not the plain-framing readFrames.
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
	c.Close()
}

// normalizeGateway appends the default AMS router port when the address
// carries none ("host" → "host:48898"). Bare IPv6 literals are handled
// correctly ("fe80::1" → "[fe80::1]:48898", bracketed forms stripped first
// to avoid double brackets); a naive strings.Contains(":") check would
// misclassify them as already carrying a port.
func normalizeGateway(addr string) string {
	if _, _, err := net.SplitHostPort(addr); err == nil {
		return addr // already host:port or [v6]:port
	}
	host := strings.TrimPrefix(addr, "[")
	host = strings.TrimSuffix(host, "]")
	return net.JoinHostPort(host, "48898")
}
