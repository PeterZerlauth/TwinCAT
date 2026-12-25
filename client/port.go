package client

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// OpenPort opens the client's AMS port through the router's private control
// plane (CmdOpenPort). The router allocates a port from its client pool
// (30000–30127) per connection and reports it here; calling OpenPort again
// on the same connection returns the same port (the AMS model is one client
// port per connection), so OpenPort is idempotent while the port is open.
//
// Two things are learned from the response and stored on the client:
//   - the port (OpenPortResponse.Port), used as SourcePort on every data
//     request and as the target the server's replies are addressed to;
//   - the router's NetId (the response header's SourceNetId), which becomes
//     the client's own NetId in LocalAddr and in the TargetNetId of
//     requests to local servers.
//
// Dial calls OpenPort automatically; call it again only after ClosePort.
func (c *Client) OpenPort() error {
	c.stateMu.Lock()
	netId := c.netId
	c.stateMu.Unlock()

	req := ads.OpenPortRequest{NetId: netId}
	hdr, payload, err := c.request(ads.Addr{}, ads.CmdOpenPort, req.Encode())
	if err != nil {
		return err
	}
	resp, err := ads.ParseOpenPortResponse(payload)
	if err != nil {
		return err
	}
	if resp.Result != 0 {
		// Defensive: the router reports failures in the header too, so
		// request would have errored already.
		return ads.Check(resp.Result, "client.OpenPort")
	}

	c.stateMu.Lock()
	c.port = resp.Port
	if !hdr.SourceNetId.IsZero() {
		c.netId = hdr.SourceNetId
	}
	c.stateMu.Unlock()
	return nil
}

// ClosePort releases the client's AMS port (CmdClosePort) and clears the
// symbol caches, since handles are scoped to the port. A subsequent
// OpenPort allocates a fresh port. Closing a port that is not open is a
// no-op (idempotent).
func (c *Client) ClosePort() error {
	c.stateMu.Lock()
	port := c.port
	c.stateMu.Unlock()
	if port == 0 {
		return nil
	}

	req := ads.ClosePortRequest{Port: port}
	if _, _, err := c.request(ads.Addr{}, ads.CmdClosePort, req.Encode()); err != nil {
		return err
	}

	c.stateMu.Lock()
	c.port = 0
	c.stateMu.Unlock()
	c.clearCaches()
	return nil
}

// clearCaches drops all symbol caches (called when the port closes and by
// reset when the target changes; the handles and info they hold are
// port-scoped and go stale).
func (c *Client) clearCaches() {
	c.cacheMu.Lock()
	c.handles = make(map[string]uint32)
	c.handleName = make(map[uint32]string)
	c.symInfo = make(map[uint32]*ads.SymbolEntry)
	c.rpcInfo = make(map[rpcKey]*rpcMethodInfo)
	c.cacheMu.Unlock()
}
