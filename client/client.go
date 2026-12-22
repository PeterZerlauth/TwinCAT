// Package client implements a synchronous ADS client (roadmap C1–C7): it
// dials a router, opens a local AMS port through the router's private
// control plane, and issues blocking requests against one target device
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
// Concurrency model (roadmap C1): one outstanding request per client. Every
// public method serializes on reqMu, so a request is written, its response
// awaited, and only then is the next one sent. Smaller mutexes keep the
// bookkeeping safe: stateMu guards port/netId/target/connected/invokeId/
// closed briefly, cacheMu the symbol caches, notifyMu the notification
// registry (notify.go), and the readLoop goroutine owns the response
// channel. Close never blocks behind an in-flight request — it marks the
// client closed, closes the notification channels, and drops the
// connection; a blocked request wakes on the closed channel.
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
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// DefaultTimeout is the per-request deadline used by Dial (mirrors the C++
// tmms default).
const DefaultTimeout = 5 * time.Second

// ErrClosed is returned by every operation once Close has been called.
var ErrClosed = errors.New("client: closed")

// ErrNotConnected is returned by every device operation (read, write,
// state, notifications, …) until Connect has bound a target device. The
// router-local operations (OpenPort, ClosePort, LocalAddr) work without
// Connect.
var ErrNotConnected = errors.New("client: not connected")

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

	// dialMu serializes the lazy router dial that Connect performs for a
	// NewClient client, so two concurrent Connects dial the router once.
	// Held only across the network dial + OpenPort, never while stateMu is
	// held (the two are always taken in the order dialMu → stateMu).
	dialMu sync.Mutex

	// stateMu guards the fields below; held only for brief reads/writes.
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
	resp chan adsFrame

	// closedCh wakes blocked requests and the readLoop when Close is called.
	closedCh  chan struct{}
	closeOnce sync.Once
}

// adsFrame is one decoded frame as delivered to waiters.
type adsFrame struct {
	hdr     ads.Header
	payload []byte
}

// Dial connects to the router at gateway ("host" or "host:port"; the port
// defaults to ads.RouterPort), opens a client AMS port through the router
// and starts the response reader. The returned client is ready for
// requests; call Close when done.
func Dial(gateway string) (*Client, error) {
	return DialTimeout(gateway, DefaultTimeout)
}

// NewClient returns an unconnected client: the struct is ready, but no
// router connection exists yet. The first Connect dials the AMS router on
// localhost (127.0.0.1:48898, the conventional place for it) and opens the
// client port, then binds the target device. Use Dial/DialTimeout instead to
// connect to a specific router up front or with a custom timeout. Call Close
// when done.
func NewClient() *Client {
	return newClientStruct(DefaultTimeout)
}

// newClientStruct returns a Client with all bookkeeping initialized but no
// router connection; the response reader is not started. NewClient uses it,
// and newClient/Dial fill in the connection.
func newClientStruct(timeout time.Duration) *Client {
	return &Client{
		timeout:    timeout,
		resp:       make(chan adsFrame, 16),
		closedCh:   make(chan struct{}),
		handles:    make(map[string]uint32),
		handleName: make(map[uint32]string),
		symInfo:    make(map[uint32]*ads.SymbolEntry),
		rpcInfo:    make(map[rpcKey]*rpcMethodInfo),
		notifies:   make(map[uint32]chan ads.Sample),
	}
}

// DialTimeout is Dial with an explicit per-request timeout.
func DialTimeout(gateway string, timeout time.Duration) (*Client, error) {
	if gateway == "" {
		gateway = "127.0.0.1"
	}
	addr := gateway
	if _, _, err := net.SplitHostPort(gateway); err != nil {
		addr = net.JoinHostPort(gateway, fmt.Sprint(ads.RouterPort))
	}

	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("client: dial %s: %w", addr, err)
	}

	c := newClient(conn, timeout)
	if err := c.OpenPort(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// newClient wires a connected transport into a Client and starts the
// response reader. Dial uses it after connecting; tests drive it with a
// scripted fake router.
func newClient(conn net.Conn, timeout time.Duration) *Client {
	c := newClientStruct(timeout)
	c.conn = conn
	go c.readLoop(conn)
	return c
}

// ensureRouter dials the local AMS router (127.0.0.1:ads.RouterPort) and
// opens the client port if the client is not connected to a router yet. It
// is a no-op once a connection exists, so it is safe to call on a client
// that came from Dial or a scripted fake. Connect calls it, which is what
// lets a NewClient client work without an explicit Dial.
func (c *Client) ensureRouter() error {
	c.stateMu.Lock()
	closed, dialed := c.closed, c.conn != nil
	c.stateMu.Unlock()
	if closed {
		return ErrClosed
	}
	if dialed {
		return nil
	}

	c.dialMu.Lock()
	defer c.dialMu.Unlock()

	// Re-check under dialMu: a concurrent Connect may have dialed already.
	c.stateMu.Lock()
	closed, dialed = c.closed, c.conn != nil
	c.stateMu.Unlock()
	if closed {
		return ErrClosed
	}
	if dialed {
		return nil
	}

	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(ads.RouterPort))
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return fmt.Errorf("client: dial %s: %w", addr, err)
	}
	c.stateMu.Lock()
	c.conn = conn
	c.stateMu.Unlock()
	go c.readLoop(conn)

	if err := c.OpenPort(); err != nil {
		_ = conn.Close()
		c.stateMu.Lock()
		c.conn = nil
		c.stateMu.Unlock()
		return err
	}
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
// ErrClosed.
func (c *Client) SetTimeout(d time.Duration) error {
	if d <= 0 {
		return fmt.Errorf("client: SetTimeout: timeout must be positive, got %s", d)
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.closed {
		return ErrClosed
	}
	c.timeout = d
	return nil
}

// Connect binds the client to one target device: every device operation
// (Read, Write, GetState, SetState, ReadDeviceInfo, symbol and
// notification calls) addresses the device at netId:port from then on.
// netId is the dotted-quad AMS NetId ("127.0.0.1.1.1"), port the device's
// AMS port (851 for a TwinCAT 3 PLC runtime, 801 for TwinCAT 2, 25000+
// for a custom server). An empty netId addresses a server on the router's
// own machine: the target becomes the router's NetId (learned from the
// OpenPort response), which is where local servers register.
//
// On a NewClient client Connect first dials the local AMS router
// (127.0.0.1:48898) and opens the client port; on a client that already has
// a router connection (Dial/DialTimeout, or a second Connect) it only binds
// the target.
//
// Connect may be called again to switch targets; the symbol caches and
// live notifications belong to the old target and are dropped (cached
// handles would otherwise silently address the new device's table). The
// router-local operations (OpenPort, ClosePort, LocalAddr) need no Connect.
//
// Typical use:
//
//	c := client.NewClient() // no dial yet; Connect dials the router
//	defer c.Close()
//	if err := c.Connect("127.0.0.1.1.1", 25000); err != nil { ... }
//	v, err := c.Read("MAIN.byByte")
func (c *Client) Connect(netId string, port uint16) error {
	var nid ads.NetId
	if netId != "" {
		var err error
		nid, err = ads.ParseNetId(netId)
		if err != nil {
			return fmt.Errorf("client: Connect: %w", err)
		}
	}
	// A NewClient client has no router connection yet; dial the local
	// router and open the port before binding the target.
	if err := c.ensureRouter(); err != nil {
		return err
	}
	if netId == "" {
		// No NetId given: address a server on the router's own machine.
		c.stateMu.Lock()
		nid = c.netId
		c.stateMu.Unlock()
	}
	c.stateMu.Lock()
	if c.closed {
		c.stateMu.Unlock()
		return ErrClosed
	}
	c.targetAddr = ads.Addr{NetId: nid, Port: port}
	c.connected = true
	c.stateMu.Unlock()
	// Everything cached or registered belongs to the old target.
	c.clearCaches()
	c.closeNotifications()
	return nil
}

// target returns the device bound via Connect. It fails with ErrClosed
// once Close has been called and with ErrNotConnected until Connect has
// bound a target.
func (c *Client) target() (ads.Addr, error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.closed {
		return ads.Addr{}, ErrClosed
	}
	if !c.connected {
		return ads.Addr{}, ErrNotConnected
	}
	return c.targetAddr, nil
}

// LocalAddr returns the client's AMS address as seen by remote servers:
// the router's NetId (learned from the OpenPort response) and the
// router-allocated port. It is meaningful while the port is open.
func (c *Client) LocalAddr() ads.Addr {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return ads.Addr{NetId: c.netId, Port: c.port}
}

// Close closes the connection and fails any in-flight or future request.
// It is safe to call multiple times and never blocks behind a request.
// Every live notification channel is closed (a ranging consumer ends). The
// router frees the client port when the connection dies, so no ClosePort
// round-trip is needed here.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.stateMu.Lock()
		c.closed = true
		conn := c.conn
		c.stateMu.Unlock()
		close(c.closedCh)
		c.clearCaches()
		c.closeNotifications()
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
		case c.resp <- adsFrame{hdr: hdr, payload: payload}:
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

// isControlCmd reports whether cmd is one of the router's private
// control-plane commands, which bypass the open-port requirement.
func isControlCmd(cmd uint16) bool {
	return cmd == ads.CmdOpenPort || cmd == ads.CmdClosePort
}

// request sends one request frame addressed to dst and waits for its
// response. It enforces the one-outstanding-per-client rule via reqMu.
//
// The header carries SourcePort = the client's open port (0 for the
// OpenPort request, which learns its port from the response payload);
// data commands require an open port and fail with ads.ErrPortNotOpen
// otherwise (roadmap C1).
//
// Response handling: frames whose InvokeId does not match are stale and
// discarded (the waiter keeps waiting, C++ reference behavior). A matched
// frame with StateFlags != Response is an ads.ErrSyncResInvalid error; a
// nonzero header ErrorCode is returned as an *ads.Error (router errors).
// Otherwise the caller receives the frame and parses the payload Result
// itself.
func (c *Client) request(dst ads.Addr, cmd uint16, payload []byte) (ads.Header, []byte, error) {
	c.reqMu.Lock()
	defer c.reqMu.Unlock()

	if c.isClosed() {
		return ads.Header{}, nil, ErrClosed
	}

	c.stateMu.Lock()
	port := c.port
	timeout := c.timeout
	conn := c.conn
	c.stateMu.Unlock()

	if conn == nil {
		// A NewClient client that never dialled: Connect (or Dial) first.
		return ads.Header{}, nil, ErrNotConnected
	}
	if port == 0 && !isControlCmd(cmd) {
		return ads.Header{}, nil, ads.Check(ads.ErrPortNotOpen.Code, "client.request")
	}

	hdr := ads.Header{
		TargetNetId: dst.NetId,
		TargetPort:  dst.Port,
		SourcePort:  port,
		CmdId:       cmd,
		StateFlags:  ads.StateFlagRequest,
		Length:      uint32(len(payload)),
		InvokeId:    c.nextInvokeId(),
	}

	frame := ads.EncodeFrame(hdr, payload)
	_ = conn.SetWriteDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(frame); err != nil {
		return ads.Header{}, nil, fmt.Errorf("client: write: %w", err)
	}

	deadline := time.After(timeout)
	for {
		select {
		case f := <-c.resp:
			if f.hdr.InvokeId != hdr.InvokeId {
				// Stale frame from an earlier, timed-out request:
				// discard and keep waiting (C++ AmsConnection).
				continue
			}
			if f.hdr.StateFlags != ads.StateFlagResponse {
				return ads.Header{}, nil, ads.Check(ads.ErrSyncResInvalid.Code, "client.request")
			}
			if f.hdr.ErrorCode != 0 {
				return ads.Header{}, nil, ads.Check(f.hdr.ErrorCode, "client.request")
			}
			return f.hdr, f.payload, nil
		case <-deadline:
			return ads.Header{}, nil, ads.Check(ads.ErrSyncTimeout.Code, "client.request")
		case <-c.closedCh:
			return ads.Header{}, nil, ErrClosed
		}
	}
}
