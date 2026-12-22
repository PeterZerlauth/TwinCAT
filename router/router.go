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
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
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
}

// NewRouter creates a router with a derived NetId and a simple
// construction/start API (roadmap R8): the NetId follows the TwinCAT
// convention — the first non-loopback IPv4 address of the host followed by
// .1.1 (AmsNetId.cpp:10-18) — and is derived at Start, so a host without a
// suitable address surfaces an error there instead of serving a silent
// zero NetId. name is a log label only. port is the TCP port to listen on
// (48898 is the standard AMS router port); 0 picks an ephemeral port that
// Address reports once Start binds. Use NewRouterWithNetId when the
// identity comes from a config file (cmd/adsrouter) or a test fixture.
func NewRouter(name string, port int) *Router {
	return newRouter(name, ads.NetId{}, fmt.Sprintf(":%d", port))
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

// NetId returns the router's AMS NetId. It is zero between NewRouter and
// Start, which derives it from the host when none was set.
func (r *Router) NetId() ads.NetId { return r.netId }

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
	return nil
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
