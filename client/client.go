// Package client implements a synchronous ADS client (roadmap C1–C7): it
// dials a router, opens a local AMS port through the router's PortConnect
// handshake, and issues blocking requests against one target device
// bound with Connect. It also carries device notifications (roadmap phase
// 2, notify.go): Notifications registers a symbol watch, the server pushes
// samples that the readLoop routes to per-notification channels, and
// DelNotification cancels.
//
// The client is target-bound (2026-12-22 redesign): Connect names the
// device every operation addresses, so no method takes an address
// parameter. The primary surface is typed and name-based —
//
//	c := client.NewClient()           // unconnected client (no dial yet)
//	defer c.Close()
//	err := c.Connect("127.0.0.1.1.1", 25000) // dial the router, bind the target
//	v, err := c.Read("MAIN.byByte")   // typed read  (native Go value)
//	err = c.Write("MAIN.byByte", 0xA5) // typed write (encoded by the symbol type)
//
// — with the raw group/offset, by-name and by-handle variants plus handle
// management kept as clearly separated advanced operations (read.go,
// write.go, symbol.go).
//
// Usage model: one client serves one server. Connect binds the single
// target device and is meant to be called once, not concurrently — the
// lazy router dial runs once and a later Connect only rebinds the target.
// Read, Write and ReadWrite (and the other device operations) are safe for
// concurrent use from several goroutines.
//
// Concurrency model (roadmap C1): one outstanding request per client —
// concurrent callers are served one at a time, the serialized model of the
// synchronous C++ AdsLib client; several outstanding requests are not
// supported. Every public method serializes on reqMu, so a request is
// written, its response awaited, and only then is the next one sent.
// Smaller mutexes keep the bookkeeping safe: stateMu guards
// port/netId/target/connected/invokeId/closed briefly, cacheMu the symbol
// caches, notifyMu the notification registry (notify.go), and the readLoop
// goroutine owns the response channel. Close never blocks behind an
// in-flight request — it marks the client closed, closes the notification
// channels, and drops the connection; a blocked request wakes on the
// closed channel.
//
// Response matching follows the C++ reference (AmsConnection.cpp): a
// response whose InvokeId does not match the waiter's is a stale frame —
// the waiter discards it and keeps waiting until its deadline
// (ads.ErrSyncTimeout). A stale response is never an immediate error.
//
// Error precedence: the AoE header's ErrorCode is checked first (router
// errors — unregistered port, missing route, tcp send — arrive there with
// an empty payload); only when it is zero is the payload's Result parsed
// and checked by the operation helpers (server data errors arrive in the
// payload; the server leaves the header ErrorCode at 0).
package client

import (
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Client is a synchronous ADS client connected to one router.
//
// Create one with NewClient (no dial; Connect dials the local router
// lazily) or Dial/DialTimeout (connects to a specific router right away).
// The zero value is not usable.
type Client struct {
	conn net.Conn

	// reqMu serializes whole requests: one outstanding request per client.
	// It is held while a request is in flight; Close does not need it.
	reqMu sync.Mutex

	// stateMu guards the fields below; held only for brief reads/writes.
	// request (via isClosed) and portConnect take it, so no caller may hold
	// it across a request; Notifications takes it under notifyMu, so no
	// caller may hold it across closeNotifications (reset runs without
	// stateMu for exactly that reason).
	stateMu    sync.Mutex
	port       uint16 // local AMS port (0 = no port open)
	netId      ads.NetId
	targetAddr ads.Addr // device bound via Connect (zero until then)
	connected  bool     // Connect has been called successfully
	closed     bool

	// invokeId is monotonic and skips 0 (like the C++ GetInvokeId).
	invokeId uint32

	// Symbol caches (roadmap C3), guarded by cacheMu:
	//   handles    — symbol name -> handle
	//   handleName — handle -> name (reverse map, for invalidation when a
	//                handle-keyed op reports ErrSymbolNotFound)
	//   symInfo    — handle -> symbol info (dataType/size/flags, for typed
	//                reads/writes; populated by SymbolInfo/ListSymbols)
	//   rpcInfo    — (symbol path, method name) -> RPC method parameter
	//                declarations (rpc.go; populated by the first
	//                InvokeRpcMethod for a method)
	// All are cleared when the port closes (handles are port-scoped).
	cacheMu    sync.Mutex
	handles    map[string]uint32
	handleName map[uint32]string
	symInfo    map[uint32]*ads.SymbolEntry
	rpcInfo    map[rpcKey]*rpcMethodInfo

	// Device-notification registry (roadmap phase 2, notify.go):
	// hNotify → sample channel. notifyMu is a leaf mutex (see the
	// concurrency notes in notify.go); Close clears and closes the
	// registry, DelNotification removes single entries.
	notifyMu sync.Mutex
	notifies map[uint32]chan ads.Sample

	// timeout is the per-request deadline, guarded by stateMu and
	// changeable via SetTimeout (request reads it once per request).
	timeout time.Duration

	// resp carries decoded response frames from the readLoop. Buffered so
	// a frame that races a timeout never blocks the reader.
	resp chan ads.Frame

	// closedCh wakes blocked requests and the readLoop when Close is called.
	closedCh  chan struct{}
	closeOnce sync.Once
}

// Dial connects to the router at gateway ("host" or "host:port"; the port
// defaults to ads.DefaultRouterPort), opens a client AMS port through the
// router and starts the response reader. The returned client is ready for
// requests; call Close when done.
func Dial(gateway string) (*Client, error) {
	return DialTimeout(gateway, ads.DefaultTimeout)
}

// NewClient returns an unconnected client: the struct is ready, but no
// router connection exists yet. The first Connect dials the local AMS router,
// opens the client port and binds the target device. Use Dial/DialTimeout instead to
// connect to a specific router up front or with a custom timeout. Call Close
// when done.
func NewClient() *Client {
	return &Client{
		timeout:    ads.DefaultTimeout,
		resp:       make(chan ads.Frame, 16),
		closedCh:   make(chan struct{}),
		handles:    make(map[string]uint32),
		handleName: make(map[uint32]string),
		symInfo:    make(map[uint32]*ads.SymbolEntry),
		rpcInfo:    make(map[rpcKey]*rpcMethodInfo),
		notifies:   make(map[uint32]chan ads.Sample),
	}
}

// DialTimeout is Dial with an explicit per-request timeout; the router dial
// itself uses ads.DefaultTimeout.

func DialTimeout(gateway string, timeout time.Duration) (*Client, error) {
	if gateway == "" {
		gateway = "127.0.0.1"
	}
	addr := gateway
	if _, _, err := net.SplitHostPort(gateway); err != nil {
		addr = net.JoinHostPort(gateway, fmt.Sprint(ads.DefaultRouterPort))
	}

	conn, err := net.DialTimeout("tcp", addr, ads.DefaultTimeout)
	if err != nil {
		return nil, fmt.Errorf("client: dial %s: %w", addr, err)
	}

	c := NewClient()
	c.stateMu.Lock()
	c.timeout = timeout
	c.conn = conn
	c.stateMu.Unlock()

	if err := c.portConnect(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	go c.readLoop(conn)
	return c, nil
}

// connectRouter dials the local AMS router (127.0.0.1:ads.DefaultRouterPort)
// and opens the client port if the client is not connected to a router yet.
// It is a no-op once a connection exists, so it is safe to call on a client
// that came from Dial or a scripted fake. Connect calls it, which is what
// lets a NewClient client work without an explicit Dial.
//
// Locking: stateMu is only taken briefly — never across the dial or
// portConnect, because request (via isClosed) takes stateMu and holding it
// here would deadlock.
func (c *Client) connectRouter() error {
	c.stateMu.Lock()
	closed, dialed := c.closed, c.conn != nil
	c.stateMu.Unlock()
	if closed {
		return ads.ErrClosed
	}
	if dialed {
		return nil
	}

	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(ads.DefaultRouterPort))
	conn, err := net.DialTimeout("tcp", addr, ads.DefaultTimeout)
	if err != nil {
		return fmt.Errorf("client: dial %s: %w", addr, err)
	}

	c.stateMu.Lock()
	c.conn = conn
	c.stateMu.Unlock()

	if err := c.portConnect(); err != nil {
		_ = conn.Close()
		c.stateMu.Lock()
		c.conn = nil
		c.stateMu.Unlock()
		return err
	}
	go c.readLoop(conn)
	return nil
}

// Timeout returns the per-request deadline currently in effect (the
// counterpart of the C++ AdsSyncGetTimeoutEx, which reads the timeout the
// AdsLib router keeps for the local port).
func (c *Client) Timeout() time.Duration {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.timeout
}

// SetTimeout changes the per-request deadline used by subsequent requests
// (the counterpart of AdsSyncSetTimeoutEx — also purely client-side: no
// wire traffic is involved). Requests already in flight keep the deadline
// they started with. d must be positive; after Close, SetTimeout returns
// ads.ErrClosed.
func (c *Client) SetTimeout(d time.Duration) error {
	if d <= 0 {
		return fmt.Errorf("client: SetTimeout: timeout must be positive, got %s", d)
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.closed {
		return ads.ErrClosed
	}
	c.timeout = d
	return nil
}

// Connect binds the target device, dialing the
// router lazily on the first call.
func (c *Client) Connect(netId string, port uint16) error {
	var nid ads.NetId
	if netId != "" {
		var err error
		nid, err = ads.ParseNetId(netId)
		if err != nil {
			return fmt.Errorf("client: Connect: %w", err)
		}
	}

	if err := c.connectRouter(); err != nil {
		return err
	}

	c.stateMu.Lock()
	if c.closed {
		c.stateMu.Unlock()
		return ads.ErrClosed
	}
	if nid.IsZero() {
		nid = c.netId
	}
	c.targetAddr = ads.Addr{NetId: nid, Port: port}
	c.connected = true
	c.stateMu.Unlock()

	c.reset()
	return nil
}

// portConnect learns the assigned port and the
// router's NetId; call before the readLoop starts.
func (c *Client) portConnect() error {
	c.stateMu.Lock()
	conn, timeout := c.conn, c.timeout
	c.stateMu.Unlock()
	if conn == nil {
		return ads.ErrNotConnected
	}

	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return fmt.Errorf("client: PortConnect: %w", err)
	}
	if _, err := conn.Write(ads.EncodePortConnectRequest()); err != nil {
		return fmt.Errorf("client: PortConnect: %w", err)
	}
	buf := make([]byte, ads.PortConnectResponseSize)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return fmt.Errorf("client: PortConnect: %w", err)
	}
	conn.SetDeadline(time.Time{})

	netId, port, err := ads.ParsePortConnectResponse(buf)
	if err != nil {
		return fmt.Errorf("client: PortConnect: %w", err)
	}

	c.stateMu.Lock()
	c.netId = netId
	c.port = port
	c.stateMu.Unlock()
	return nil
}

// target returns the device bound via Connect. It fails with ads.ErrClosed
// once Close has been called and with ads.ErrNotConnected until Connect has
// bound a target.
func (c *Client) target() (ads.Addr, error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.closed {
		return ads.Addr{}, ads.ErrClosed
	}
	if !c.connected {
		return ads.Addr{}, ads.ErrNotConnected
	}
	return c.targetAddr, nil
}

// LocalAddr returns the client's AMS address as seen by remote servers:
// the router's NetId (learned from the PortConnect response) and the
// router-allocated port. It is meaningful while the port is open.
func (c *Client) LocalAddr() ads.Addr {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return ads.Addr{NetId: c.netId, Port: c.port}
}

// reset drops everything that belongs to a previous target or connection:
// the symbol caches (handles are port-scoped and go stale with the target)
// and every live notification channel. Connect calls it when binding a new
// target, Close before dropping the connection. It runs without stateMu
// (see the locking note in Connect).
func (c *Client) reset() {
	c.clearCaches()
	c.closeNotifications()
}

// Close closes the connection and fails any in-flight or future request.
// It is safe to call multiple times and never blocks behind a request.
// Every live notification channel is closed (a ranging consumer ends). The
// router frees the client port when the connection dies, so no port-close
// round-trip is needed here.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.stateMu.Lock()
		c.closed = true
		conn := c.conn
		c.stateMu.Unlock()
		close(c.closedCh)
		c.reset()
		if conn != nil { // a NewClient client may never have dialled
			_ = conn.Close()
		}
	})
	return nil
}

// isClosed reports whether Close has been called.
func (c *Client) isClosed() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.closed
}

// readLoop decodes frames until the connection dies or Close is called.
// Device notification pushes (CmdDevNote 0x08) are server-initiated and are
// classified by cmdId before any response handling — the C++ client does the
// same (AmsConnection.cpp:426-429) — so they never reach the request
// waiters and go to dispatchPush instead. Every other frame is pushed to
// resp; waiters discard frames whose InvokeId does not match theirs (stale
// frames from timed-out requests), so the matching logic lives in request,
// not here.
func (c *Client) readLoop(conn net.Conn) {
	for {
		hdr, payload, err := ads.DecodeFrame(conn)
		if err != nil {
			return
		}
		if hdr.CmdId == ads.CmdDevNote {
			c.dispatchPush(payload)
			continue
		}
		select {
		case c.resp <- ads.Frame{Header: hdr, Payload: payload}:
		case <-c.closedCh:
			return
		}
	}
}

// nextInvokeId returns the next request invokeId, skipping 0.
func (c *Client) nextInvokeId() uint32 {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.invokeId++
	if c.invokeId == 0 {
		c.invokeId++
	}
	return c.invokeId
}

// request sends one frame and waits for its response;
// stale frames are discarded, one request at a time.
func (c *Client) request(
	dst ads.Addr,
	cmd uint16,
	payload []byte,
) (ads.Header, []byte, error) {
	c.reqMu.Lock()
	defer c.reqMu.Unlock()

	if c.isClosed() {
		return ads.Header{}, nil, ads.ErrClosed
	}

	c.stateMu.Lock()
	conn, netId, port, timeout := c.conn, c.netId, c.port, c.timeout
	c.stateMu.Unlock()
	if conn == nil {
		return ads.Header{}, nil, ads.ErrNotConnected
	}

	hdr := ads.Header{
		TargetNetId: dst.NetId,
		TargetPort:  dst.Port,
		SourceNetId: netId,
		SourcePort:  port,
		CmdId:       cmd,
		StateFlags:  ads.StateFlagRequest,
		Length:      uint32(len(payload)),
		InvokeId:    c.nextInvokeId(),
	}

	if err := conn.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return ads.Header{}, nil, fmt.Errorf("client: set deadline: %w", err)
	}
	frame := ads.EncodeFrame(hdr, payload)
	n, err := conn.Write(frame)
	conn.SetWriteDeadline(time.Time{})
	if err != nil {
		return ads.Header{}, nil, fmt.Errorf("client: write: %w", err)
	}
	if n != len(frame) {
		return ads.Header{}, nil, io.ErrShortWrite
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case f := <-c.resp:
			if f.Header.InvokeId != hdr.InvokeId {
				continue // stale frame from a timed-out request
			}
			if f.Header.StateFlags != ads.StateFlagResponse {
				return ads.Header{}, nil, ads.Check(
					ads.ErrSyncResInvalid.Code, "client.request")
			}
			if f.Header.ErrorCode != 0 {
				return ads.Header{}, nil, ads.Check(
					f.Header.ErrorCode, "client.request")
			}
			return f.Header, f.Payload, nil
		case <-timer.C:
			return ads.Header{}, nil, ads.ErrSyncTimeout
		case <-c.closedCh:
			return ads.Header{}, nil, ads.ErrClosed
		}
	}
}
