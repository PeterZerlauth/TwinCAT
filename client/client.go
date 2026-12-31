// Package client implements a synchronous ADS client.
// One target device per client; one request at a time.
package client

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"log/slog"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/logging"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// respPrefixMax is the largest response prefix the
// decode-target path carries (read: result+size).
const respPrefixMax = 8

// respFrame is one response frame crossing the readLoop
// to request handoff; a split prefix rides by value.
type respFrame struct {
	hdr     ads.Header
	payload []byte
	prefix  [respPrefixMax]byte
	pfxLen  int
}

// Client is a synchronous ADS client bound to one router.
// Create with NewClient or Dial; unusable zero value.
type Client struct {
	conn net.Conn

	// log is this client's own protocol logger, off by
	// default; assigned once in NewClient, never nil.
	log *logging.Logger

	// reqMu allows one outstanding request per client.
	reqMu sync.Mutex

	// stateMu guards all shared state below; held
	// briefly, never across a request.
	stateMu    sync.Mutex
	port       uint16 // local AMS port (0 = no port open)
	netId      ads.NetId
	targetAddr ads.Address // device bound via Connect (zero until then)
	connected  bool        // Connect bound the target; Close clears it

	// invokeId is monotonic and skips 0; mutated
	// under reqMu inside request.
	invokeId uint32

	// respTimer is the reused response deadline timer;
	// mutated under reqMu inside roundTrip.
	respTimer *time.Timer

	// writeBuf is the reused request-frame buffer;
	// mutated under reqMu inside roundTrip. It skips the
	// per-request frame make on the write hot path.
	writeBuf []byte

	// Symbol caches under stateMu; cleared when the
	// port closes (handles are port-scoped).
	handles       map[string]uint32
	handleName    map[uint32]string
	symInfo       map[uint32]*symbol.SymbolEntry
	symInfoByName map[string]*symbol.SymbolEntry
	rpcInfo       map[rpcKey]*rpcMethodInfo

	// Notification registry under stateMu.
	notifies map[uint32]chan ads.Sample

	// timeout: per-request deadline, guarded by stateMu.
	timeout time.Duration

	// packMode: struct layout for ReadStruct/WriteStruct,
	// guarded by stateMu; aligned (TC3 default) unless set.
	packMode symbol.StructLayout

	// resp carries response frames from the readLoop;
	// buffered so frames racing timeouts never block.
	resp chan respFrame

	// Decode-target fast path under decodeMu: the
	// readLoop decodes pendingInvokeId's payload into it.
	decodeMu        sync.Mutex
	decodeTarget    []byte
	decodePrefixLen int
	pendingInvokeId uint32

	// closedCh wakes blocked requests on Close.
	closedCh  chan struct{}
	closeOnce sync.Once
}

// NewClient returns an unconnected client. Connect
// dials the router lazily; Dial connects up front.
func NewClient() *Client {
	return &Client{
		log:           logging.New(),
		timeout:       ads.DefaultTimeout,
		resp:          make(chan respFrame, 16),
		closedCh:      make(chan struct{}),
		handles:       make(map[string]uint32),
		handleName:    make(map[uint32]string),
		symInfo:       make(map[uint32]*symbol.SymbolEntry),
		symInfoByName: make(map[string]*symbol.SymbolEntry),
		rpcInfo:       make(map[rpcKey]*rpcMethodInfo),
		notifies:      make(map[uint32]chan ads.Sample),
	}
}

// Logging sets the protocol log level; only levels
// below Info (Debug) print. Off by default.
func (c *Client) Logging(level slog.Level) { c.log.SetLevel(level) }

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
	if c.isClosed() {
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
	if c.isClosed() {
		c.stateMu.Unlock()
		return ads.ErrClosed
	}
	if nid.IsZero() {
		nid = c.netId
	}
	c.targetAddr = ads.Address{NetId: nid, Port: port}
	c.connected = true
	c.stateMu.Unlock()

	if c.log.Enabled() {
		c.log.Logf("target=%s port=%d", nid, port)
	}
	c.reset()
	return nil
}

// LocalAddress returns the client's AMS address as the
// router sees it: NetId plus allocated port.
func (c *Client) LocalAddress() ads.Address {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return ads.Address{NetId: c.netId, Port: c.port}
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
		if c.log.Enabled() {
			c.log.Logf("closing")
		}
		c.stateMu.Lock()
		c.connected = false
		conn := c.conn
		close(c.closedCh) // wakes blocked requests
		c.stateMu.Unlock()
		c.reset()
		if conn != nil { // a NewClient client may never have dialled
			_ = conn.Close()
		}
	})
	return nil
}

// isClosed reports whether Close has been called.
func (c *Client) isClosed() bool {
	select {
	case <-c.closedCh:
		return true
	default:
		return false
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
	cmd uint16,
	payload []byte,
) (ads.Header, []byte, error) {
	return c.requestSplit(cmd, payload, nil)
}

// requestSplit sends a frame whose payload is two
// parts (pre + data), copied once into the frame.
func (c *Client) requestSplit(
	cmd uint16,
	pre, data []byte,
) (ads.Header, []byte, error) {
	f, err := c.roundTrip(cmd, pre, data, nil, 0)
	return f.hdr, f.payload, err
}

// roundTrip sends one frame and waits for its response.
// With dst set, the payload decodes into dst (less pfxLen).
func (c *Client) roundTrip(
	cmd uint16,
	pre, data []byte,
	dst []byte,
	pfxLen int,
) (respFrame, error) {
	c.reqMu.Lock()
	defer c.reqMu.Unlock()

	c.stateMu.Lock()
	conn, netId, port, timeout, target, connected := c.conn, c.netId, c.port, c.timeout, c.targetAddr, c.connected
	closed := c.isClosed()
	c.stateMu.Unlock()
	if closed {
		return respFrame{}, ads.ErrClosed
	}
	if conn == nil || !connected {
		return respFrame{}, ads.ErrNotConnected
	}

	hdr := ads.Header{
		TargetNetId: target.NetId,
		TargetPort:  target.Port,
		SourceNetId: netId,
		SourcePort:  port,
		CmdId:       cmd,
		StateFlags:  ads.StateFlagRequest,
		Length:      uint32(len(pre) + len(data)),
		InvokeId:    c.nextInvokeId(),
	}

	// Arm before the write so a fast readLoop still
	// decodes into dst; the defer disarms on every exit.
	if dst != nil {
		c.armDecode(hdr.InvokeId, dst, pfxLen)
		defer c.disarmDecode()
	}

	if err := conn.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return respFrame{}, fmt.Errorf("client: set deadline: %w", err)
	}
	frame := ads.EncodeFrameSplitInto(c.writeBuf, hdr, pre, data)
	c.writeBuf = frame
	n, err := conn.Write(frame)
	_ = conn.SetWriteDeadline(time.Time{})
	if err != nil {
		return respFrame{}, fmt.Errorf("client: write: %w", err)
	}
	if n != len(frame) {
		return respFrame{}, io.ErrShortWrite
	}
	if c.log.Enabled() {
		if len(pre) >= 8 && logHasAddr(cmd) {
			c.log.Logf("-> cmd=0x%04X grp=0x%04X off=%d len=%d invokeId=%d",
				cmd, binary.LittleEndian.Uint32(pre),
				binary.LittleEndian.Uint32(pre[4:8]),
				hdr.Length, hdr.InvokeId)
		} else {
			c.log.Logf("-> cmd=0x%04X len=%d invokeId=%d",
				cmd, hdr.Length, hdr.InvokeId)
		}
	}

	c.armRespTimer(timeout)
	defer c.respTimer.Stop()
	for {
		select {
		case f := <-c.resp:
			if f.hdr.InvokeId != hdr.InvokeId {
				continue // stale frame from a timed-out request
			}
			if c.log.Enabled() {
				c.log.Logf("<- invokeId=%d flags=0x%X err=0x%X len=%d",
					f.hdr.InvokeId, f.hdr.StateFlags, f.hdr.ErrorCode, len(f.payload))
				payload := f.payload
				if len(payload) > 12 {
					payload = payload[:12]
				}
				if len(payload) > 0 {
					c.log.Logf("   resp[0:%d]=% X", len(payload), payload)
				}
			}
			if f.hdr.StateFlags != ads.StateFlagResponse {
				return respFrame{}, ads.Check(
					ads.ErrSyncResInvalid.Code, "client.request")
			}
			if f.hdr.ErrorCode != 0 {
				return respFrame{}, ads.Check(
					f.hdr.ErrorCode, "client.request")
			}
			return f, nil
		case <-c.respTimer.C:
			return respFrame{}, ads.ErrSyncTimeout
		case <-c.closedCh:
			return respFrame{}, ads.ErrClosed
		}
	}
}

// logHasAddr reports whether this command's payload
// prefix starts with IGroup/IOffset (read/write cmds).
func logHasAddr(cmd uint16) bool {
	return cmd == ads.CmdRead || cmd == ads.CmdWrite || cmd == ads.CmdReadWrite
}

// armDecode readies dst as the decode target for the
// given invokeId; reqMu serializes callers.
func (c *Client) armDecode(invokeId uint32, dst []byte, pfxLen int) {
	c.decodeMu.Lock()
	c.decodeTarget = dst
	c.decodePrefixLen = pfxLen
	c.pendingInvokeId = invokeId
	c.decodeMu.Unlock()
}

// disarmDecode clears the target, blocking until any
// in-flight readLoop write into it has finished.
func (c *Client) disarmDecode() {
	c.decodeMu.Lock()
	c.decodeTarget = nil
	c.decodePrefixLen = 0
	c.pendingInvokeId = 0
	c.decodeMu.Unlock()
}

// armRespTimer readies the reused response timer
// for one request; reqMu serializes all callers.
func (c *Client) armRespTimer(d time.Duration) {
	if c.respTimer == nil {
		c.respTimer = time.NewTimer(d)
		return
	}
	c.respTimer.Stop()
	c.respTimer.Reset(d)
}
