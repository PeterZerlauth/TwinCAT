package client

import "github.com/PeterZerlauth/TwinCAT/symbol"

// clearCaches drops the symbol caches. Called by reset
// and on symbol-handle release.
func (c *Client) clearCaches() {
	c.stateMu.Lock()
	c.handles = make(map[string]uint32)
	c.handleName = make(map[uint32]string)
	c.symInfo = make(map[uint32]*symbol.SymbolEntry)
	c.symInfoByName = make(map[string]*symbol.SymbolEntry)
	c.rpcInfo = make(map[rpcKey]*rpcMethodInfo)
	c.stateMu.Unlock()
}
