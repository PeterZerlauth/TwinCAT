// Package client implements a synchronous ADS client.
// One target device per client; one request at a time.
package client

import (
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Client is a synchronous ADS client bound to one router.
// Create with NewClient or Dial; unusable zero value.
type Client struct {
	conn net.Conn

	// reqMu allows one outstanding request per client.
	reqMu sync.Mutex

	// stateMu guards all shared state below; held
	// briefly, never across a request.
	stateMu    sync.Mutex
	port       uint16 // local AMS port (0 = no port open)
	netId      ads.NetId
	targetAddr ads.Addr // device bound via Connect (zero until then)
	connected  bool     // Connect has been called successfully
	closed     bool

	// invokeId is monotonic and skips 0; mutated
	// under reqMu inside request.
	invokeId uint32

	// Symbol caches under stateMu; cleared when the
	// port closes (handles are port-scoped).
	handles    map[string]uint32
	handleName map[uint32]string
	symInfo    map[uint32]*ads.SymbolEntry
	rpcInfo    map[rpcKey]*rpcMethodInfo

	// Notification registry under stateMu.
	notifies map[uint32]chan ads.Sample

	// timeout: per-request deadline, guarded by stateMu.
	timeout time.Duration

	// resp carries response frames from the readLoop;
	// buffered so frames racing timeouts never block.
	resp chan ads.Frame

	// closedCh wakes blocked requests on Close.
	closedCh  chan struct{}
	closeOnce sync.Once
}

// Dial connects to the router at gateway and opens
// a client AMS port. Call Close when done.
func Dial(gateway string) (*Client, error) {
	return DialTimeout(gateway, ads.DefaultTimeout)
}

// NewClient returns an unconnected client. Connect
// dials the router lazily; Dial connects up front.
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

// DialTimeout is Dial with an explicit per-request
// timeout; the router dial uses ads.DefaultTimeout.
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
	// Disable Nagle, as the AdsLib reference does.
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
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

// connectRouter dials the local router and opens the
// port; a no-op once connected.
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
	// Disable Nagle, as the AdsLib reference does.
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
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

// Timeout returns the current per-request deadline.
func (c *Client) Timeout() time.Duration {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.timeout
}

// SetTimeout changes the per-request deadline for later
// requests; d must be positive.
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

// Connect binds the target device, dialing the router
// lazily on the first call.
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

// target returns the device bound via Connect, or an
// error when closed or unbound.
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

// LocalAddr returns the client's AMS address as the
// router sees it: NetId plus allocated port.
func (c *Client) LocalAddr() ads.Addr {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return ads.Addr{NetId: c.netId, Port: c.port}
}

// reset drops the symbol caches and closes every live
// notification channel. Connect and Close call it.
func (c *Client) reset() {
	c.clearCaches()
	c.closeNotifications()
}

// Close closes the connection and fails in-flight
// and future requests. Safe to call repeatedly.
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

// readLoop decodes frames until the connection dies
// or Close is called; pushes go to dispatchPush.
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

// nextInvokeId returns the next invokeId, skipping 0.
// The caller must hold reqMu.
func (c *Client) nextInvokeId() uint32 {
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
	return c.requestSplit(dst, cmd, payload, nil)
}

// requestSplit sends a frame whose payload is two
// parts (pre + data), copied once into the frame.
func (c *Client) requestSplit(
	dst ads.Addr,
	cmd uint16,
	pre, data []byte,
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
		Length:      uint32(len(pre) + len(data)),
		InvokeId:    c.nextInvokeId(),
	}

	if err := conn.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return ads.Header{}, nil, fmt.Errorf("client: set deadline: %w", err)
	}
	frame := ads.EncodeFrameSplit(hdr, pre, data)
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
