package router

import (
	"net"
	"strings"
	"sync"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
)

// dialTimeout bounds a single attempt to connect to a remote router.
const dialTimeout = 10 * time.Second

// route is one entry of the route table: the path to a remote router.
// The connection is dialed lazily (first use) and re-dialed if it drops;
// refs mirrors the C++ mapping refcount semantics.
type route struct {
	netId   ads.NetId // remote NetId
	gateway string    // host or host:port of the remote router

	mu      sync.Mutex
	conn    *amsConn // nil until connected
	refs    int
	dialing bool
	dialCh  chan struct{} // closed when an in-flight dial finishes

	owner *Router
}

// AddRoute registers (or reuses) a route to the remote NetId via gateway
// ("host" or "host:port"; default port 48898). An existing route's refcount
// is incremented. The dial is attempted but a failure is not fatal: the
// route stays registered and the dispatcher re-dials on first use.
func (r *Router) AddRoute(netId ads.NetId, gateway string) error {
	r.mu.Lock()
	rt, ok := r.routes[netId]
	if !ok {
		rt = &route{
			netId:   netId,
			gateway: normalizeGateway(gateway),
			owner:   r,
		}
		r.routes[netId] = rt
		rt.refs = 1
	} else {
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

// dial opens the TCP connection to the remote router.
func (rt *route) dial() (*amsConn, error) {
	c, err := net.DialTimeout("tcp", rt.gateway, dialTimeout)
	if err != nil {
		return nil, err
	}
	return &amsConn{Conn: c}, nil
}

// close terminates the route's connection, if any.
func (rt *route) close() {
	rt.mu.Lock()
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
func (rt *route) readLoop() {
	rt.mu.Lock()
	c := rt.conn
	rt.mu.Unlock()
	if c == nil {
		return
	}
	rt.owner.readFrames(c)

	rt.mu.Lock()
	if rt.conn == c {
		rt.conn = nil
	}
	rt.mu.Unlock()
	c.Close()
}

// normalizeGateway appends the default AMS router port when the address
// carries none ("host" → "host:48898").
func normalizeGateway(addr string) string {
	if strings.Contains(addr, ":") {
		return addr
	}
	return addr + ":48898"
}
