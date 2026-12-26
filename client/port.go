package client

import (
	"github.com/PeterZerlauth/TwinCAT/ads"
)

// clearCaches drops the symbol caches. Called by reset
// and on symbol-handle release.
func (c *Client) clearCaches() {
	c.cacheMu.Lock()
	c.handles = make(map[string]uint32)
	c.handleName = make(map[uint32]string)
	c.symInfo = make(map[uint32]*ads.SymbolEntry)
	c.rpcInfo = make(map[rpcKey]*rpcMethodInfo)
	c.cacheMu.Unlock()
}
