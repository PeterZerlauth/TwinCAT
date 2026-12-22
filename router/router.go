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
	"net"
	"sync"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
)

// Router is the central AMS router service.
type Router struct {
	netId      ads.NetId // this router's AMS NetId
	listenAddr string    // e.g. ":48898"

	mu      sync.Mutex
	ports   map[uint16]*portEntry      // registered local AMS ports
	routes  map[ads.NetId]*route       // remote NetId → outbound connection
	pending map[pendingKey]*pendingReq // outstanding forwarded requests

	ln      net.Listener
	closing chan struct{}

	requestTimeout time.Duration // pending-request lifetime (default 30s)
}

// NewRouter creates a router for the given NetId listening on listenAddr.
func NewRouter(netId ads.NetId, listenAddr string) *Router {
	return &Router{
		netId:      netId,
		listenAddr: listenAddr,
		ports:      make(map[uint16]*portEntry),
		routes:     make(map[ads.NetId]*route),
		pending:    make(map[pendingKey]*pendingReq),
		closing:    make(chan struct{}),
	}
}

// NetId returns the router's AMS NetId.
func (r *Router) NetId() ads.NetId { return r.netId }

// ListenAndServe opens the listener and serves connections until Close.
// there should be a Start func, investigate it i think the router is a client and shuld connet to the server,
// maybe rename it in Start()
func (r *Router) ListenAndServe() error {
	ln, err := net.Listen("tcp", r.listenAddr)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if r.ln != nil {
		r.mu.Unlock()
		ln.Close()
		return nil // already serving
	}
	r.ln = ln
	r.mu.Unlock()

	r.startReaper()

	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-r.closing:
				return nil
			default:
				return err
			}
		}
		go r.serveConn(conn)
	}
}

// Addr returns the router's listen address (empty before ListenAndServe).
// rename it in Address()
func (r *Router) Addr() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ln == nil {
		return ""
	}
	return r.ln.Addr().String()
}

// Close stops the listener and all connections.
// rename it in Stop()
func (r *Router) Close() error {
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
