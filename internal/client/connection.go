package client

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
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

// DialDirect connects to a real AMS router without the
// PortConnect handshake: frames go straight onto the TCP
// socket, stamped with srcNetId/srcPort. The pair must be
// routable on the target router or its replies vanish.
// Call Close when done.
func DialDirect(gateway string, srcNetId ads.NetId, srcPort uint16) (*Client, error) {
	return DialDirectTimeout(gateway, srcNetId, srcPort, ads.DefaultTimeout)
}

// DialDirectTimeout is DialDirect with an explicit
// per-request timeout.
func DialDirectTimeout(
	gateway string,
	srcNetId ads.NetId,
	srcPort uint16,
	timeout time.Duration,
) (*Client, error) {
	if srcNetId.IsZero() {
		return nil, errors.New("client: DialDirect: zero source NetId")
	}
	conn, err := dialGateway(gateway)
	if err != nil {
		return nil, err
	}
	c := NewClient()
	c.stateMu.Lock()
	c.timeout = timeout
	c.conn = conn
	c.netId = srcNetId
	c.port = srcPort
	c.stateMu.Unlock()
	go c.readLoop(conn)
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
	// Buffer the conn: the header and payload reads are
	// small; bufio turns them into fewer syscalls.
	rd := bufio.NewReader(conn)
	for {
		hdr, payloadLen, err := ads.ReadFrameHeader(rd)
		if err != nil {
			return
		}
		if hdr.CmdId == ads.CmdDevNote {
			f, err := c.recvFresh(rd, hdr, payloadLen)
			if err != nil {
				return
			}
			c.dispatchPush(f.payload)
			continue
		}
		f, err := c.recvResponse(rd, hdr, payloadLen)
		if err != nil {
			return
		}
		select {
		case c.resp <- f:
		case <-c.closedCh:
			return
		}
	}
}

// recvResponse reads one response payload, into the armed
// decode target when the frame matches it.
func (c *Client) recvResponse(
	rd io.Reader,
	hdr ads.Header,
	payloadLen int,
) (respFrame, error) {
	c.decodeMu.Lock()
	target, pfxLen, pending := c.decodeTarget, c.decodePrefixLen, c.pendingInvokeId
	matched := pending != 0 && hdr.InvokeId == pending &&
		payloadLen >= pfxLen && payloadLen-pfxLen <= len(target)
	if !matched {
		c.decodeMu.Unlock()
		return c.recvFresh(rd, hdr, payloadLen)
	}

	f := respFrame{hdr: hdr}
	if pfxLen > 0 {
		if _, err := io.ReadFull(rd, f.prefix[:pfxLen]); err != nil {
			c.decodeMu.Unlock()
			return respFrame{}, err
		}
		f.pfxLen = pfxLen
	}
	f.payload = target[:payloadLen-pfxLen]
	if _, err := io.ReadFull(rd, f.payload); err != nil {
		c.decodeMu.Unlock()
		return respFrame{}, err
	}
	c.decodeMu.Unlock()
	return f, nil
}

// recvFresh reads a payload into a new buffer; used for
// pushes and for responses that miss the decode target.
func (c *Client) recvFresh(
	rd io.Reader,
	hdr ads.Header,
	payloadLen int,
) (respFrame, error) {
	payload := make([]byte, payloadLen)
	if _, err := io.ReadFull(rd, payload); err != nil {
		return respFrame{}, err
	}
	return respFrame{hdr: hdr, payload: payload}, nil
}
