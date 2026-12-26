package client

import (
	"encoding/binary"
	"fmt"
	"sort"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// symbolInfoReadSize is the read size requested for
// single-symbol info (0xF009).
const symbolInfoReadSize = 1 << 16

// CreateVariableHandle resolves a symbol name to its u32 handle
// (0xF003), caching the result.
func (c *Client) CreateVariableHandle(name string) (uint32, error) {
	if name == "" {
		return 0, fmt.Errorf("client: empty symbol name")
	}

	c.cacheMu.Lock()
	h, ok := c.handles[name]
	c.cacheMu.Unlock()

	if ok {
		return h, nil
	}

	// Symbol name with NULL terminator.
	writeData := append([]byte(name), 0)

	data, err := c.ReadWrite(
		ads.IGrpSymHndByName,
		0,
		4,
		writeData,
	)
	if err != nil {
		return 0, err
	}

	if len(data) != 4 {
		return 0, fmt.Errorf(
			"client: invalid handle response size: %d",
			len(data),
		)
	}

	handle := binary.LittleEndian.Uint32(data)

	c.cachePut(name, handle)

	return handle, nil
}

// DeleteVariableHandle frees a symbol handle on the server
// (0xF006) and drops its cache entries.
func (c *Client) DeleteVariableHandle(handle uint32) error {
	dst, err := c.target()
	if err != nil {
		return err
	}
	data := make([]byte, 4)
	binary.LittleEndian.PutUint32(data, handle)
	req := ads.WriteRequest{IGroup: ads.IGrpSymReleaseHnd, IOffset: 0, Size: 4, Data: data}

	_, respPayload, err := c.request(dst, ads.CmdWrite, req.Encode())
	if err != nil {
		c.invalidateHandle(handle)
		return err
	}
	wr, err := ads.ParseWriteResponse(respPayload)
	if err != nil {
		return err
	}
	if wr.Result != 0 {
		c.invalidateHandle(handle)
		return ads.Check(wr.Result, "client.DeleteVariableHandle")
	}
	c.invalidateHandle(handle)
	return nil
}

// ListSymbols returns the whole symbol table
// (0xF00C then 0xF00B) and caches every entry.
func (c *Client) ListSymbols() ([]ads.SymbolEntry, error) {
	dst, err := c.target()
	if err != nil {
		return nil, err
	}
	// How big is the blob?
	infoReq := ads.ReadRequest{IGroup: ads.IGrpSymUploadInfo, Size: 8}
	_, infoPayload, err := c.request(dst, ads.CmdRead, infoReq.Encode())
	if err != nil {
		return nil, err
	}
	info, err := ads.ParseReadResponse(infoPayload)
	if err != nil {
		return nil, err
	}
	if info.Result != 0 {
		return nil, ads.Check(info.Result, "client.ListSymbols")
	}
	if len(info.Data) < 8 {
		return nil, fmt.Errorf("client: short upload info: %d bytes", len(info.Data))
	}
	blobSize := binary.LittleEndian.Uint32(info.Data[4:8])

	// Empty table → empty blob, no entries.
	if blobSize == 0 {
		return nil, nil
	}
	blobReq := ads.ReadRequest{IGroup: ads.IGrpSymUpload, Size: blobSize}
	_, blobPayload, err := c.request(dst, ads.CmdRead, blobReq.Encode())
	if err != nil {
		return nil, err
	}
	rr, err := ads.ParseReadResponse(blobPayload)
	if err != nil {
		return nil, err
	}
	if rr.Result != 0 {
		return nil, ads.Check(rr.Result, "client.ListSymbols")
	}
	entries, err := ads.ParseSymbolEntries(rr.Data)
	if err != nil {
		return nil, err
	}

	c.cacheMu.Lock()
	for i := range entries {
		e := entries[i]
		c.handles[e.Name] = e.IOffset
		c.handleName[e.IOffset] = e.Name
		entry := e
		c.symInfo[e.IOffset] = &entry
	}
	c.cacheMu.Unlock()
	return entries, nil
}

// DataTypes returns the distinct data type codes of
// every symbol, sorted ascending.
func (c *Client) DataTypes() ([]uint32, error) {
	entries, err := c.ListSymbols()
	if err != nil {
		return nil, err
	}
	seen := make(map[uint32]bool, len(entries))
	out := make([]uint32, 0, len(entries))
	for _, e := range entries {
		if !seen[e.DataType] {
			seen[e.DataType] = true
			out = append(out, e.DataType)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// SymbolInfo returns the info entry for one symbol
// (0xF009) and caches it under the handle.
func (c *Client) SymbolInfo(name string) (ads.SymbolEntry, error) {
	dst, err := c.target()
	if err != nil {
		return ads.SymbolEntry{}, err
	}
	handle, err := c.CreateVariableHandle(name)
	if err != nil {
		return ads.SymbolEntry{}, err
	}

	req := ads.ReadRequest{IGroup: ads.IGrpSymInfoByNameEx, Size: symbolInfoReadSize}
	payload := append(req.Encode(), []byte(name)...)
	_, respPayload, err := c.request(dst, ads.CmdRead, payload)
	if err != nil {
		c.invalidateName(name)
		return ads.SymbolEntry{}, err
	}
	rr, err := ads.ParseReadResponse(respPayload)
	if err != nil {
		return ads.SymbolEntry{}, err
	}
	if rr.Result != 0 {
		c.invalidateName(name)
		return ads.SymbolEntry{}, ads.Check(rr.Result, "client.SymbolInfo")
	}
	entries, err := ads.ParseSymbolEntries(rr.Data)
	if err != nil {
		return ads.SymbolEntry{}, err
	}
	if len(entries) == 0 {
		return ads.SymbolEntry{}, fmt.Errorf("client: no symbol info for %q", name)
	}

	entry := entries[0]
	c.cacheMu.Lock()
	c.symInfo[handle] = &entry
	c.handleName[handle] = name
	c.cacheMu.Unlock()
	return entry, nil
}

// SymbolInfoRaw reads the info blob for one symbol
// (0xF009) without handle lookup or cache updates.
func (c *Client) SymbolInfoRaw(name string) ([]byte, error) {
	if name == "" {
		return nil, fmt.Errorf("client: empty symbol name")
	}
	dst, err := c.target()
	if err != nil {
		return nil, err
	}
	req := ads.ReadRequest{IGroup: ads.IGrpSymInfoByNameEx, Size: symbolInfoReadSize}
	payload := append(req.Encode(), []byte(name)...)
	_, respPayload, err := c.request(dst, ads.CmdRead, payload)
	if err != nil {
		return nil, err
	}
	rr, err := ads.ParseReadResponse(respPayload)
	if err != nil {
		return nil, err
	}
	if rr.Result != 0 {
		return nil, ads.Check(rr.Result, "client.SymbolInfoRaw")
	}
	return rr.Data, nil
}

// DownloadSymbols registers symbol definitions on the
// target (0xF00A), then clears the symbol caches.
func (c *Client) DownloadSymbols(entries []ads.SymbolEntry) error {
	dst, err := c.target()
	if err != nil {
		return err
	}
	blob := ads.EncodeSymbolEntries(entries)
	req := ads.WriteRequest{IGroup: ads.IGrpSymDownload, Size: uint32(len(blob)), Data: blob}
	_, respPayload, err := c.request(dst, ads.CmdWrite, req.Encode())
	if err != nil {
		return err
	}
	wr, err := ads.ParseWriteResponse(respPayload)
	if err != nil {
		return err
	}
	if wr.Result != 0 {
		return ads.Check(wr.Result, "client.DownloadSymbols")
	}
	c.clearCaches()
	return nil
}

// symInfoFor returns the symbol info for name,
// fetching it via SymbolInfo when not cached.
func (c *Client) symInfoFor(name string) (ads.SymbolEntry, error) {
	handle, err := c.CreateVariableHandle(name)
	if err != nil {
		return ads.SymbolEntry{}, err
	}
	c.cacheMu.Lock()
	e, ok := c.symInfo[handle]
	c.cacheMu.Unlock()
	if ok {
		return *e, nil
	}
	return c.SymbolInfo(name)
}

// cachePut records a name→handle pair and its reverse.
func (c *Client) cachePut(name string, handle uint32) {
	c.cacheMu.Lock()
	c.handles[name] = handle
	c.handleName[handle] = name
	c.cacheMu.Unlock()
}

// invalidateName drops every cache entry for a name;
// called when a name-keyed op fails.
func (c *Client) invalidateName(name string) {
	c.cacheMu.Lock()
	delete(c.handles, name)
	for h, n := range c.handleName {
		if n == name {
			delete(c.handleName, h)
			delete(c.symInfo, h)
		}
	}
	c.cacheMu.Unlock()
}

// invalidateHandle drops every cache entry for a
// handle, using the reverse map for its name.
func (c *Client) invalidateHandle(handle uint32) {
	c.cacheMu.Lock()
	if name, ok := c.handleName[handle]; ok {
		delete(c.handles, name)
		delete(c.handleName, handle)
	}
	delete(c.symInfo, handle)
	c.cacheMu.Unlock()
}
