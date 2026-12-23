// Package router implements the AMS router service: one process per PC,
// listening on TCP :48898, owning the AMS port namespace (30000–30127 for
// clients, config-declared ports for servers) and the route table of remote
// NetIds. It dispatches frames to local ports or forwards them to a remote
// router.
//
// Design rules (see roadmap.md): flat code, one goroutine per connection
// (reader), mutex-guarded shared state, no closures, stdlib only.
package router

import (
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Router is the central AMS router service.
type Router struct {
	name       string    // log label (NewRouter); empty when built via NewRouterWithNetId
	netId      ads.NetId // this router's AMS NetId (derived at Start when zero)
	listenAddr string    // e.g. ":48898"

	mu      sync.Mutex
	ports   map[uint16]*portEntry      // registered local AMS ports
	routes  map[ads.NetId]*route       // remote NetId → outbound connection
	pending map[pendingKey]*pendingReq // outstanding forwarded requests

	ln      net.Listener
	closing chan struct{}
	done    chan struct{} // closed when the accept loop exits (nil before Start)

	requestTimeout time.Duration // pending-request lifetime (default 30s)

	tlsPort   int          // Secure ADS TLS listener port (0 = disabled)
	tlsConfig *TlsConfig   // Secure ADS TLS config (nil = disabled)
	tlsLn     net.Listener // Secure ADS TLS listener (nil = disabled)
}

// NewRouter loads the router configuration from a JSON file and returns a
// ready-to-run router: name, NetId, listen address and the remote route
// table all come from the config (see roadmap.md "Router configuration" —
// AmsRouter.NetId and AmsRouter.TcpPort are the required keys,
// RemoteConnections is optional). This is the constructor cmd/adsrouter
// uses; NewRouterWithNetId remains for test fixtures and callers that build
// the identity programmatically.
func NewRouter(configPath string) (*Router, error) {
	cfg, err := LoadConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	netId, err := cfg.NetId()
	if err != nil {
		return nil, fmt.Errorf("parse netId: %w", err)
	}
	r := newRouter(cfg.AmsRouter.Name, netId, cfg.ListenAddr())
	r.tlsPort = cfg.AmsRouter.TlsPort
	r.tlsConfig = cfg.AmsRouter.Tls.ToRuntime()
	cfg.LoadRoutes(r)
	return r, nil
}

// NewRouterWithNetId creates a router with an explicit NetId and listen
// address (e.g. "127.0.0.1:48898", or ":0" for an ephemeral port that
// Address reports after Start).
func NewRouterWithNetId(netId ads.NetId, listenAddr string) *Router {
	return newRouter("", netId, listenAddr)
}

func newRouter(name string, netId ads.NetId, listenAddr string) *Router {
	return &Router{
		name:       name,
		netId:      netId,
		listenAddr: listenAddr,
		ports:      make(map[uint16]*portEntry),
		routes:     make(map[ads.NetId]*route),
		pending:    make(map[pendingKey]*pendingReq),
		closing:    make(chan struct{}),
	}
}

// Name returns the router's log label (set by NewRouter; empty for
// NewRouterWithNetId).
func (r *Router) Name() string { return r.name }

// logf logs a router-scoped message through the stdlib logger, prefixed
// with the router's name when it has one (NewRouter sets it from the
// config; test routers built via NewRouterWithNetId do not).
func (r *Router) logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if r.name != "" {
		msg = r.name + ": " + msg
	}
	log.Print(msg)
}

// NetId returns the router's AMS NetId, set at construction by NewRouter
// and NewRouterWithNetId.
func (r *Router) NetId() ads.NetId { return r.netId }

// ListenAddr returns the configured TCP listen address (the ":port" form
// net.Listen takes). It never changes; once the listener binds, Address
// reports the bound address.
func (r *Router) ListenAddr() string { return r.listenAddr }

// RouteCount returns the number of remote routes in the route table.
func (r *Router) RouteCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.routes)
}

// bind opens the listener and records it (and NetId derivation for
// NewRouter routers). It reports ok=false when the router is already
// serving — the fresh listener is closed and the error is nil, so callers
// treat Start/Run as idempotent. The caller must not hold r.mu.
func (r *Router) bind() (ln net.Listener, ok bool, err error) {
	if r.netId == (ads.NetId{}) {
		id, derr := deriveNetId()
		if derr != nil {
			return nil, false, derr
		}
		// Set before the listener exists and before any serve goroutine
		// starts: no reader can observe this write concurrently.
		r.netId = id
	}
	ln, err = net.Listen("tcp", r.listenAddr)
	if err != nil {
		return nil, false, err
	}
	r.mu.Lock()
	if r.ln != nil {
		r.mu.Unlock()
		ln.Close()
		return nil, false, nil // already serving
	}
	r.ln = ln
	if r.done == nil {
		r.done = make(chan struct{})
	}
	r.mu.Unlock()

	r.startReaper()
	return ln, true, nil
}

// Start binds the listener synchronously and serves connections in a
// background goroutine (roadmap R8): bind errors — and NetId derivation
// failure — surface at the call site, while the serve phase runs detached.
// Stop shuts the router down; Wait joins the serve goroutine. A second
// Start while serving is a no-op (nil). Run is the blocking twin for
// main-goroutine callers.
func (r *Router) Start() error {
	ln, ok, err := r.bind()
	if err != nil || !ok {
		return err
	}
	go func() { _ = r.acceptLoop(ln) }()
	if err := r.startTLSListener(); err != nil {
		return err
	}
	return nil
}

// startTLSListener opens the Secure ADS TLS listener if configured (tlsPort
// > 0 and tlsConfig != nil). The server TLS policy (certificate, SharedCA
// client verification) is loaded once here, and acceptTLSLoop runs in the
// background wrapping each accepted conn with the policy.
func (r *Router) startTLSListener() error {
	if r.tlsConfig == nil || r.tlsPort == 0 {
		return nil // TLS disabled
	}

	tlsCfg, err := serverTLSPolicy(r.tlsConfig)
	if err != nil {
		return fmt.Errorf("tls policy: %w", err)
	}

	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", r.tlsPort))
	if err != nil {
		return fmt.Errorf("tls listen: %w", err)
	}

	r.mu.Lock()
	if r.tlsLn != nil {
		r.mu.Unlock()
		ln.Close()
		return nil // already serving
	}
	r.tlsLn = ln
	r.mu.Unlock()

	go r.acceptTLSLoop(ln, tlsCfg)
	return nil
}

// acceptTLSLoop accepts TLS connections, wraps each raw conn with the server
// TLS policy, and hands it to serveTLSConn.
func (r *Router) acceptTLSLoop(ln net.Listener, tlsCfg *tls.Config) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-r.closing:
				return
			default:
				r.logf("tls accept error: %v", err)
				return
			}
		}
		go r.serveTLSConn(tls.Server(conn, tlsCfg))
	}
}

// serveTLSConn handles a single TLS connection: handshake, TlsConnectInfo
// exchange, port allocation, then the headerless secure frame loop. On exit
// it releases everything the conn owns.
func (r *Router) serveTLSConn(conn net.Conn) {
	ac := &amsConn{Conn: conn, isTLS: true}
	defer func() {
		r.cleanupConn(ac)
		conn.Close()
	}()

	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		r.logf("tls conn: not a tls.Conn")
		return
	}

	if err := tlsConn.Handshake(); err != nil {
		r.logf("tls handshake: %v", err)
		return
	}

	// TlsConnectInfo exchange
	if err := handleTlsConnectInfoServer(tlsConn, r.netId, r.tlsConfig); err != nil {
		r.logf("tls connect info: %v", err)
		return
	}

	// Inbound TLS conns carry AMS client traffic and need a
	// router-allocated port, exactly like the plain listener (serveConn).
	r.mu.Lock()
	p, err := r.allocatePort()
	if err != nil {
		r.mu.Unlock()
		r.logf("port pool exhausted (%v); closing tls connection", err)
		return
	}
	_ = r.bindPort(p, kindClient, ac, nil)
	ac.port = p
	r.mu.Unlock()

	r.readFramesSecure(ac)
}

// Run binds and serves in the calling goroutine, returning the accept
// loop's error — the blocking twin of Start for main-goroutine callers
// (cmd/adsrouter wires its signal handler to Stop). When the router is
// already serving it just waits for the running serve phase to end.
func (r *Router) Run() error {
	ln, ok, err := r.bind()
	if err != nil {
		return err
	}
	if !ok {
		r.Wait() // already serving: join the running phase
		return nil
	}
	return r.acceptLoop(ln)
}

// acceptLoop accepts connections until the listener closes (Stop or an
// accept error) and closes the done channel on the way out. A Stop-driven
// close is a clean exit (nil); any other Accept error is returned.
func (r *Router) acceptLoop(ln net.Listener) error {
	defer close(r.done)
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-r.closing:
				return nil // stopped: clean exit
			default:
				return err
			}
		}
		go r.serveConn(conn)
	}
}

// Wait blocks until the accept loop started by Start or Run has exited
// (after Stop). It returns immediately when the router never started or
// already stopped.
func (r *Router) Wait() {
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done != nil {
		<-done
	}
}

// Address returns the router's listen address (empty before Start).
func (r *Router) Address() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ln == nil {
		return ""
	}
	return r.ln.Addr().String()
}

// Stop stops the listener and all connections. It is terminal: after
// Stop the router does not serve again (construct a new Router).
func (r *Router) Stop() error {
	r.mu.Lock()
	select {
	case <-r.closing:
		r.mu.Unlock()
		return nil // already closed
	default:
		close(r.closing)
	}
	ln := r.ln
	r.ln = nil
	tlsLn := r.tlsLn
	r.tlsLn = nil
	ports := make([]*portEntry, 0, len(r.ports))
	for _, p := range r.ports {
		ports = append(ports, p)
	}
	routes := make([]*route, 0, len(r.routes))
	for _, rt := range r.routes {
		routes = append(routes, rt)
	}
	r.routes = make(map[ads.NetId]*route)
	r.pending = make(map[pendingKey]*pendingReq)
	r.mu.Unlock()

	if ln != nil {
		ln.Close()
	}
	if tlsLn != nil {
		tlsLn.Close()
	}
	for _, p := range ports {
		if p.conn != nil {
			p.conn.Close()
		}
	}
	for _, rt := range routes {
		rt.close()
	}
	return nil
}

// startReaper runs a background goroutine that periodically removes
// stale entries from the pending table (requests whose response never
// arrived). Without this, long-lived connections that lose responses would
// leak memory in r.pending until the connection closes.
func (r *Router) startReaper() {
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.closing:
				return
			case <-ticker.C:
				r.reapPending()
			}
		}
	}()
}

// reapPending removes all expired entries from the pending table.
func (r *Router) reapPending() {
	r.mu.Lock()
	now := time.Now()
	for key, pr := range r.pending {
		if now.After(pr.deadline) {
			delete(r.pending, key)
		}
	}
	r.mu.Unlock()
}
