// Package router implements the AMS router service.
// It owns the AMS port namespace and route table.
package router

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/logging"
	"log/slog"
)

// Router is the central AMS router service.
type Router struct {
	name       string     // log label (NewRouter); empty when built via NewRouterWithNetId
	netId      ads.NetId  // this router's AMS NetId (derived at Start when zero)
	listenAddr string     // e.g. ":48898"
	secureOnly bool       // AllowUnsecureAds=false: no plain TCP listener
	info       ConfigInfo // loaded-config snapshot for startup display

	// DisableAds* config toggles: switch listeners off.
	disableTcp       bool // no plain AMS/TCP listener
	disableTls       bool // no Secure ADS TLS listener
	disableDiscovery bool // no UDP discovery/ADDROUTE

	// log is this router's protocol logger (Info by
	// default); assigned in newRouter, never nil.
	log *logging.Logger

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

	// tlsFingerprint is the SHA-256 hex of the TLS leaf
	// cert; advertised in discovery (tag 18) when set.
	tlsFingerprint string

	udpAddr string         // UDP services listen address ("" = disabled)
	udpLn   net.PacketConn // UDP listener: discovery + ADDROUTE (nil = off)
}

// NewRouter loads the router from a JSON config file.
// A missing file selects zero-config defaults.
func NewRouter(configPath string) (*Router, error) {
	cfg, err := LoadConfig(configPath)
	source := configPath
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("load config: %w", err)
		}
		// Zero-config: no file; empty config with the
		// standard port defaults.
		cfg, err = ParseConfig([]byte("{}"))
		if err != nil {
			return nil, fmt.Errorf("zero-config defaults: %w", err)
		}
		source = ""
	}
	if err := cfg.applyDefaults(); err != nil {
		return nil, err
	}
	var netId ads.NetId
	if cfg.AmsRouter.NetId != "" {
		netId, err = cfg.NetId()
		if err != nil {
			return nil, fmt.Errorf("parse netId: %w", err)
		}
	}
	// Zero NetId: bind() derives it at Start.
	r := newRouter(cfg.AmsRouter.Name, netId, cfg.ListenAddress())
	r.secureOnly = !cfg.allowUnsecure()
	r.disableTcp = cfg.AmsRouter.DisableAdsTcpListening
	r.disableTls = cfg.AmsRouter.DisableAdsTlsListening
	r.disableDiscovery = cfg.AmsRouter.DisableAdsDiscovery
	r.tlsPort = cfg.AmsRouter.TlsPort
	r.tlsConfig = cfg.AmsRouter.Tls.ToRuntime()
	if cfg.AmsRouter.UdpPort != 0 {
		r.udpAddr = fmt.Sprintf(":%d", cfg.AmsRouter.UdpPort)
	}
	if err := r.applyLogging(cfg.AmsRouter.Logging); err != nil {
		return nil, fmt.Errorf("logging: %w", err)
	}
	r.info = configSnapshot(source, cfg, r.secureOnly)
	cfg.LoadRoutes(r)
	return r, nil
}

// NewRouterWithNetId creates a router with an
// explicit NetId and listen address.
func NewRouterWithNetId(netId ads.NetId, listenAddr string) *Router {
	return newRouter("", netId, listenAddr)
}

func newRouter(name string, netId ads.NetId, listenAddr string) *Router {
	return &Router{
		name:       name,
		netId:      netId,
		listenAddr: listenAddr,
		log:        logging.New(),
		ports:      make(map[uint16]*portEntry),
		routes:     make(map[ads.NetId]*route),
		pending:    make(map[pendingKey]*pendingReq),
		closing:    make(chan struct{}),
	}
}

// Name returns the router's log label.
func (r *Router) Name() string { return r.name }

// Logging sets the protocol log level. Information is
// the default; Debug adds protocol traces.
func (r *Router) Logging(level slog.Level) { r.log.SetLevel(level) }

// logf logs a router-scoped error, prefixed with the
// router's name when set.
func (r *Router) logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if r.name != "" {
		msg = r.name + ": " + msg
	}
	r.log.Error(msg)
}

// NetId returns the router's AMS NetId.
func (r *Router) NetId() ads.NetId { return r.netId }

// ListenAddress returns the configured listen address.
func (r *Router) ListenAddress() string { return r.listenAddr }

// SecureOnly reports whether the router serves Secure
// ADS only (AllowUnsecureAds=false in the config).
func (r *Router) SecureOnly() bool { return r.secureOnly }

// RouteCount returns the number of remote routes.
func (r *Router) RouteCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.routes)
}

// bind opens the listener and records it. It
// reports ok=false when already serving.
func (r *Router) bind() (ln net.Listener, ok bool, err error) {
	if r.netId == (ads.NetId{}) {
		id, derr := deriveNetId()
		if derr != nil {
			return nil, false, derr
		}
		// Set before the listener exists: no reader can
		// observe this write concurrently.
		r.netId = id
	}
	if !r.anyListenerEnabled() {
		r.log.Warn("no listener will bind: ADS TCP, Secure ADS and UDP are all disabled")
	}
	if r.secureOnly || r.disableTcp {
		return r.beginNoPlainListener()
	}
	ln, err = net.Listen("tcp", r.listenAddr)
	if err != nil {
		return nil, false, err
	}
	r.mu.Lock()
	if r.ln != nil {
		r.mu.Unlock()
		_ = ln.Close()
		return nil, false, nil // already serving
	}
	r.ln = ln
	if r.done == nil {
		r.done = make(chan struct{})
	}
	r.mu.Unlock()

	r.startReaper()
	r.log.Info("router listening", "addr", r.listenAddr)
	return ln, true, nil
}

// Start binds synchronously and serves in a
// background goroutine. Run is the blocking twin.
func (r *Router) Start() error {
	ln, ok, err := r.bind()
	if err != nil || !ok {
		return err
	}
	if ln != nil {
		go func() { _ = r.acceptLoop(ln) }()
	}
	if err := r.startTLSListener(); err != nil {
		return err
	}
	return r.startUDPService()
}

// anyListenerEnabled reports whether at least one of
// the three listeners binds at Start.
func (r *Router) anyListenerEnabled() bool {
	plain := !r.secureOnly && !r.disableTcp
	tls := r.tlsConfig != nil && r.tlsPort != 0 && !r.disableTls
	return plain || tls || (r.udpAddr != "" && !r.disableDiscovery)
}

// beginNoPlainListener initialises serving without a
// plain TCP listener (secure-only or DisableAdsTcpListening).
// The done channel closes on Stop so Wait keeps working.
func (r *Router) beginNoPlainListener() (net.Listener, bool, error) {
	r.mu.Lock()
	if r.done != nil {
		r.mu.Unlock()
		return nil, false, nil // already serving
	}
	r.done = make(chan struct{})
	r.mu.Unlock()
	go func() {
		<-r.closing
		close(r.done)
	}()
	r.startReaper()
	if r.secureOnly {
		r.log.Info("unsecure ADS disabled; serving Secure ADS only", "tlsPort", r.tlsPort)
	} else {
		r.log.Info("plain ADS TCP listener disabled (DisableAdsTcpListening)", "tlsPort", r.tlsPort)
	}
	return nil, true, nil
}

// cacheTLSCertFingerprint computes and stores the SHA-256
// fingerprint (lowercase hex) of the router's TLS leaf
// cert so discovery can advertise it (tag 18).
func (r *Router) cacheTLSCertFingerprint() {
	pair, err := r.tlsConfig.LoadKeyPair()
	if err != nil {
		r.log.Warn("tls fingerprint: load cert", "err", err.Error())
		return
	}
	if len(pair.Certificate) == 0 {
		return
	}
	sum := sha256.Sum256(pair.Certificate[0])
	r.tlsFingerprint = hex.EncodeToString(sum[:])
}

// startTLSListener opens the Secure ADS TLS
// listener when TLS is configured.
func (r *Router) startTLSListener() error {
	if r.tlsConfig == nil || r.tlsPort == 0 || r.disableTls {
		return nil // TLS disabled
	}

	tlsCfg, err := serverTLSPolicy(r.tlsConfig)
	if err != nil {
		return fmt.Errorf("tls policy: %w", err)
	}
	r.cacheTLSCertFingerprint()

	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", r.tlsPort))
	if err != nil {
		return fmt.Errorf("tls listen: %w", err)
	}

	r.mu.Lock()
	if r.tlsLn != nil {
		r.mu.Unlock()
		_ = ln.Close()
		return nil // already serving
	}
	r.tlsLn = ln
	r.mu.Unlock()
	r.log.Info("tls listening", "port", r.tlsPort)

	go r.acceptTLSLoop(ln, tlsCfg)
	return nil
}

// acceptTLSLoop accepts TLS connections and wraps
// each conn with the server TLS policy.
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

// serveTLSConn handles one TLS connection:
// handshake, TlsConnectInfo, then the frame loop.
func (r *Router) serveTLSConn(conn net.Conn) {
	ac := &amsConn{Conn: conn, isTLS: true}
	defer func() {
		if ac.port != 0 {
			r.log.Info("secure client disconnected", "port", ac.port)
		}
		r.cleanupConn(ac)
		_ = conn.Close()
	}()

	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		r.logf("tls conn: not a tls.Conn")
		return
	}

	if err := tlsConn.Handshake(); err != nil {
		r.logSecureFailure(conn.RemoteAddr(), "handshake", err)
		return
	}

	// TlsConnectInfo exchange
	if err := handleTlsConnectInfoServer(tlsConn, r.netId, r.tlsConfig); err != nil {
		r.logSecureFailure(conn.RemoteAddr(), "connect-info", err)
		return
	}

	// Like the plain listener, TLS client conns get a
	// router-allocated port.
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
	r.log.Info("secure client connected", "port", p, "addr", conn.RemoteAddr())

	r.readFramesSecure(ac)
}

// logSecureFailure records a failed Secure ADS
// connection attempt (TwinCAT logs a dedicated event).
func (r *Router) logSecureFailure(addr net.Addr, stage string, err error) {
	r.log.Warn("secure connection failed",
		"addr", addr.String(), "stage", stage, "err", err.Error())
}

// Run is the blocking twin of Start: it binds and
// serves in the calling goroutine.
func (r *Router) Run() error {
	ln, ok, err := r.bind()
	if err != nil {
		return err
	}
	if !ok {
		r.Wait() // already serving: join the running phase
		return nil
	}
	if err := r.startTLSListener(); err != nil {
		return err
	}
	if err := r.startUDPService(); err != nil {
		return err
	}
	if ln == nil {
		r.Wait() // secure-only: block until stopped
		return nil
	}
	return r.acceptLoop(ln)
}

// acceptLoop accepts connections until the
// listener closes; a Stop-driven exit is clean.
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

// Wait blocks until the accept loop exits.
func (r *Router) Wait() {
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done != nil {
		<-done
	}
}

// Address returns the router's listen address.
// Empty before Start.
func (r *Router) Address() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ln == nil {
		return ""
	}
	return r.ln.Addr().String()
}

// Stop stops the listener and all connections.
// It is terminal: the router does not serve again.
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
	udpLn := r.udpLn
	r.udpLn = nil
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
		_ = ln.Close()
	}
	if tlsLn != nil {
		_ = tlsLn.Close()
	}
	if udpLn != nil {
		_ = udpLn.Close()
	}
	for _, p := range ports {
		if p.conn != nil {
			_ = p.conn.Close()
		}
	}
	for _, rt := range routes {
		rt.close()
	}
	r.log.Info("router stopped")
	return nil
}

// startReaper periodically removes stale entries
// from the pending table.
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

// reapPending drops expired pendings; route conns
// that miss maxConnMisses in a row get evicted.
func (r *Router) reapPending() {
	r.mu.Lock()
	now := time.Now()
	var evict []*pendingReq
	for key, pr := range r.pending {
		if !now.After(pr.deadline) {
			continue
		}
		delete(r.pending, key)
		if pr.routeConn == nil {
			continue // local forward: nothing to attribute
		}
		if pr.routeConn.misses.Add(1) >= maxConnMisses {
			evict = append(evict, pr)
		}
	}
	r.mu.Unlock()

	// Eviction takes rt.mu; run it outside r.mu.
	for _, pr := range evict {
		if pr.route != nil {
			pr.route.evictConn(pr.routeConn)
		}
	}
}
