package client

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// Dial connects to the router at gateway and opens
// a client AMS port. Call Close when done.
func Dial(gateway string) (*Client, error) {
	return DialTimeout(gateway, ads.DefaultTimeout)
}

// DialTimeout is Dial with an explicit per-request
// timeout; the router dial uses ads.DefaultTimeout.
func DialTimeout(gateway string, timeout time.Duration) (*Client, error) {
	conn, err := dialGateway(gateway)
	if err != nil {
		return nil, err
	}
	c := NewClient()
	c.stateMu.Lock()
	c.timeout = timeout
	c.stateMu.Unlock()
	if err := c.attachConn(conn); err != nil {
		return nil, err
	}
	return c, nil
}

// dialGateway resolves the gateway address (empty =
// localhost), dials the router, and disables Nagle.
func dialGateway(gateway string) (net.Conn, error) {
	if gateway == "" {
		gateway = "127.0.0.1"
	}
	addr := gateway
	if _, _, err := net.SplitHostPort(gateway); err != nil {
		addr = net.JoinHostPort(gateway, strconv.Itoa(ads.DefaultRouterPort))
	}
	conn, err := net.DialTimeout("tcp", addr, ads.DefaultTimeout)
	if err != nil {
		return nil, fmt.Errorf("client: dial %s: %w", addr, err)
	}
	// Disable Nagle, as the AdsLib reference does.
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	return conn, nil
}

// attachConn stores conn, runs the port handshake, and
// starts the readLoop; it rolls back on failure.
func (c *Client) attachConn(conn net.Conn) error {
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

// connectRouter dials the local router and opens the
// port; a no-op once connected.
func (c *Client) connectRouter() error {
	if c.isClosed() {
		return ads.ErrClosed
	}
	c.stateMu.Lock()
	dialed := c.conn != nil
	c.stateMu.Unlock()
	if dialed {
		return nil
	}
	conn, err := dialGateway("")
	if err != nil {
		return err
	}
	return c.attachConn(conn)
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
	_ = conn.SetDeadline(time.Time{})

	netId, port, err := ads.ParsePortConnectResponse(buf)
	if err != nil {
		return fmt.Errorf("client: PortConnect: %w", err)
	}

	if c.log.Enabled() {
		c.log.Logf("router=%s port=%d", netId, port)
	}

	c.stateMu.Lock()
	c.netId = netId
	c.port = port
	c.stateMu.Unlock()
	return nil
}

// readLoop decodes frames until the connection dies
// or Close is called; pushes go to dispatchPush.
func (c *Client) readLoop(conn net.Conn) {
	// Buffer the conn: DecodeFrame does three small
	// reads per frame; bufio turns them into one syscall.
	rd := bufio.NewReader(conn)
	for {
		hdr, payload, err := ads.DecodeFrame(rd)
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
