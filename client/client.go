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
	"encoding/binary"
	"fmt"
	"io"
	"log"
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
	// request (via isClosed) and OpenPort take it, so no caller may hold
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
// router connection exists yet. The first Connect dials the AMS router on
// localhost (127.0.0.1:48898, the conventional place for it) and opens the
// client port, then binds the target device. Use Dial/DialTimeout instead to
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
	go c.readLoop(conn)

	if err := c.OpenPort(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// connectRouter dials the local AMS router (127.0.0.1:ads.DefaultRouterPort)
// and opens the client port if the client is not connected to a router yet.
// It is a no-op once a connection exists, so it is safe to call on a client
// that came from Dial or a scripted fake. Connect calls it, which is what
// lets a NewClient client work without an explicit Dial.
//
// Locking: stateMu is only taken briefly — never across the dial or
// OpenPort, because request (via isClosed) takes stateMu and holding it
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

// Refactor, because it was not working on windows

// go run .
// 2026/12/26 14:46:11 Connecting to TwinCAT...
// 2026/12/26 14:46:11 [ADS] connectRouter: starting
// 2026/12/26 14:46:11 [ADS] dialing router: 127.0.0.1:48898
// 2026/12/26 14:46:11 [ADS] TCP connected: 127.0.0.1:55926 -> 127.0.0.1:48898
// 2026/12/26 14:46:11 [ADS] PortConnect TX: 00 10 02 00 00 00 00 00
// 2026/12/26 14:46:11 [ADS] PortConnect RX header: 00 10 08 00 00 00
// 2026/12/26 14:46:11 [ADS] PortConnect RX payload: C0 A8 38 01 01 01 3D 80
// 2026/12/26 14:46:11 [ADS] PortConnect SUCCESS: NetID=192.168.56.1.1.1 Port=32829
// 2026/12/26 14:46:11 [ADS] router ready: NetID=192.168.56.1.1.1 Port=32829
// 2026/12/26 14:46:11 Connected successfully
// 2026/12/26 14:46:11 [ADS] readLoop started
// 2026/12/26 14:46:21 Closing ADS connection

func (c *Client) Connect(netId string, port uint16) error {
	var nid ads.NetId

	// Parse target AMS Net ID.
	if netId != "" {
		var err error
		nid, err = ads.ParseNetId(netId)
		if err != nil {
			return fmt.Errorf("client: Connect: %w", err)
		}
	}
	_ = nid

	// Connect to local ADS Router.
	conn, err := net.DialTimeout("tcp", "127.0.0.1:48898", 5*time.Second)
	if err != nil {
		return fmt.Errorf("client: Connect: TCP: %w", err)
	}

	// Send AMS Router PortConnect.
	request := []byte{
		0x00, 0x10,
		0x02, 0x00,
		0x00, 0x00,
		0x00, 0x00,
	}

	if _, err := conn.Write(request); err != nil {
		conn.Close()
		return fmt.Errorf("client: Connect: PortConnect: %w", err)
	}

	// Receive AMS Router response.
	response := make([]byte, 14)
	if _, err := io.ReadFull(conn, response); err != nil {
		conn.Close()
		return fmt.Errorf("client: Connect: PortConnect response: %w", err)
	}

	// Validate response.
	if binary.LittleEndian.Uint16(response[0:2]) != 0x1000 ||
		binary.LittleEndian.Uint32(response[2:6]) != 8 {
		conn.Close()
		return fmt.Errorf("client: Connect: invalid PortConnect response: % X", response)
	}

	// Extract router-assigned local AMS Net ID.
	c.netId = ads.NetId{
		response[6], response[7], response[8],
		response[9], response[10], response[11],
	}

	// Extract router-assigned local ADS port.
	c.port = binary.LittleEndian.Uint16(response[12:14])

	c.stateMu.Lock()

	if c.closed {
		c.stateMu.Unlock()
		conn.Close()
		return ads.ErrClosed
	}

	// Store router connection information.
	c.conn = conn

	c.targetAddr = ads.Addr{
		NetId: c.netId,
		Port:  port,
	}

	c.connected = true

	c.stateMu.Unlock()

	// Reset target-specific state without holding stateMu.
	c.reset()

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
// the router's NetId (learned from the OpenPort response) and the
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
// router frees the client port when the connection dies, so no ClosePort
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

	if c.conn == nil {
		return ads.Header{}, nil, ads.ErrNotConnected
	}

	hdr := ads.Header{
		TargetNetId: dst.NetId,
		TargetPort:  dst.Port,
		SourceNetId: c.netId,
		SourcePort:  c.port,
		CmdId:       cmd,
		StateFlags:  ads.StateFlagRequest,
		Length:      uint32(len(payload)),
		InvokeId:    c.nextInvokeId(),
	}

	frame := ads.EncodeFrame(hdr, payload)

	log.Printf("[ADS] TX: Cmd=0x%04X InvokeID=%d", cmd, hdr.InvokeId)
	log.Printf("[ADS] TX: Source=%s:%d", c.netId, c.port)
	log.Printf("[ADS] TX: Target=%s:%d", dst.NetId, dst.Port)
	log.Printf("[ADS] TX: Payload=%d bytes Frame=%d bytes",
		len(payload), len(frame))

	if err := c.conn.SetDeadline(time.Now().Add(c.timeout)); err != nil {
		return ads.Header{}, nil, fmt.Errorf("client: set deadline: %w", err)
	}
	defer c.conn.SetDeadline(time.Time{})

	// Send complete AMS/TCP frame.
	n, err := c.conn.Write(frame)
	if err != nil {
		return ads.Header{}, nil, fmt.Errorf("client: write: %w", err)
	}

	if n != len(frame) {
		return ads.Header{}, nil, io.ErrShortWrite
	}

	log.Printf("[ADS] TX OK: wrote %d bytes", n)

	// Read AMS/TCP header (6 bytes).
	var tcpHeader [6]byte

	if _, err := io.ReadFull(c.conn, tcpHeader[:]); err != nil {
		return ads.Header{}, nil, fmt.Errorf("client: read TCP header: %w", err)
	}

	// AMS/TCP: first 2 bytes are reserved, next 4 bytes are length.
	frameLen := binary.LittleEndian.Uint32(tcpHeader[2:6])

	log.Printf("[ADS] RX: AMS/TCP frame length=%d", frameLen)

	// AMS header (32 bytes) + ADS payload.
	if frameLen < 32 {
		return ads.Header{}, nil, fmt.Errorf(
			"client: invalid AMS/TCP frame length: %d",
			frameLen,
		)
	}

	if frameLen > 32+16*1024*1024 {
		return ads.Header{}, nil, fmt.Errorf(
			"client: AMS/TCP frame too large: %d",
			frameLen,
		)
	}

	body := make([]byte, frameLen)

	if _, err := io.ReadFull(c.conn, body); err != nil {
		return ads.Header{}, nil, fmt.Errorf("client: read AMS frame: %w", err)
	}

	// Decode AMS header and payload.
	respHeader, respPayload, err := DecodeFrameBody(body)
	if err != nil {
		return ads.Header{}, nil, fmt.Errorf("client: decode AMS response: %w", err)
	}

	log.Printf("[ADS] RX: Cmd=0x%04X InvokeID=%d Flags=0x%04X Error=0x%08X Payload=%d",
		respHeader.CmdId,
		respHeader.InvokeId,
		respHeader.StateFlags,
		respHeader.ErrorCode,
		len(respPayload))

	if respHeader.InvokeId != hdr.InvokeId {
		return ads.Header{}, nil, fmt.Errorf(
			"client: invoke ID mismatch: expected=%d received=%d",
			hdr.InvokeId,
			respHeader.InvokeId,
		)
	}

	if respHeader.StateFlags != ads.StateFlagResponse {
		return ads.Header{}, nil, ads.Check(
			ads.ErrSyncResInvalid.Code,
			"client.request",
		)
	}

	if respHeader.ErrorCode != 0 {
		return ads.Header{}, nil, ads.Check(
			respHeader.ErrorCode,
			"client.request",
		)
	}

	log.Printf("[ADS] RX OK: InvokeID=%d", respHeader.InvokeId)

	return respHeader, respPayload, nil
}

// DecodeFrameBody decodes an AMS frame body.
//
// The body consists of:
//   - 32-byte AMS header
//   - ADS payload (variable length)
//
// The 6-byte AMS/TCP header must already have been removed.
func DecodeFrameBody(body []byte) (ads.Header, []byte, error) {
	const amsHeaderSize = 32

	if len(body) < amsHeaderSize {
		return ads.Header{}, nil, fmt.Errorf(
			"ads: AMS frame body too short: %d < %d",
			len(body),
			amsHeaderSize,
		)
	}

	hdr := ads.Header{
		TargetNetId: ads.NetId{
			body[0],
			body[1],
			body[2],
			body[3],
			body[4],
			body[5],
		},
		TargetPort: binary.LittleEndian.Uint16(body[6:8]),
		SourceNetId: ads.NetId{
			body[8],
			body[9],
			body[10],
			body[11],
			body[12],
			body[13],
		},
		SourcePort: binary.LittleEndian.Uint16(body[14:16]),
		CmdId:      binary.LittleEndian.Uint16(body[16:18]),
		StateFlags: binary.LittleEndian.Uint16(body[18:20]),
		Length:     binary.LittleEndian.Uint32(body[20:24]),
		ErrorCode:  binary.LittleEndian.Uint32(body[24:28]),
		InvokeId:   binary.LittleEndian.Uint32(body[28:32]),
	}

	if uint64(hdr.Length) != uint64(len(body)-amsHeaderSize) {
		return ads.Header{}, nil, fmt.Errorf(
			"ads: invalid AMS payload length: header=%d actual=%d",
			hdr.Length,
			len(body)-amsHeaderSize,
		)
	}

	payload := body[amsHeaderSize:]

	return hdr, payload, nil
}
