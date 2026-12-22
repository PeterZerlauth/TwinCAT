package router

import (
	"fmt"
	"net"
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
	netId   ads.NetId // remote NetId
	gateway string    // host or host:port of the remote router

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
	gw := normalizeGateway(gateway)
	r.mu.Lock()
	rt, ok := r.routes[netId]
	if !ok {
		rt = &route{
			netId:   netId,
			gateway: gw,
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

// dial opens the TCP connection to the remote router.
func (rt *route) dial() (*amsConn, error) {
	c, err := net.DialTimeout("tcp", rt.gateway, dialTimeout)
	if err != nil {
		return nil, err
	}
	return &amsConn{Conn: c, isRoute: true}, nil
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
