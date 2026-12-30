package client

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

// symbolInfoReadSize is the read size requested for
// single-symbol info (0xF009).
const symbolInfoReadSize = 1 << 16

// CreateHandle resolves a symbol name to its u32 handle
// (0xF003), caching the result.
func (c *Client) CreateHandle(name string) (uint32, error) {
	if name == "" {
		return 0, errors.New("client: empty symbol name")
	}

	c.stateMu.Lock()
	h, ok := c.handles[name]
	c.stateMu.Unlock()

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

// DeleteHandle frees a symbol handle on the server
// (0xF006) and drops its cache entries.
func (c *Client) DeleteHandle(handle uint32) error {
	data := make([]byte, 4)
	binary.LittleEndian.PutUint32(data, handle)
	req := ads.WriteRequest{IGroup: ads.IGrpSymReleaseHnd, IOffset: 0, Size: 4, Data: data}

	_, respPayload, err := c.request(ads.CmdWrite, req.Encode())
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
		return ads.Check(wr.Result, "client.DeleteHandle")
	}
	c.invalidateHandle(handle)
	return nil
}

// ListSymbols returns the whole symbol table
// (0xF00C then 0xF00B) and caches every entry.
func (c *Client) ListSymbols() ([]symbol.SymbolEntry, error) {
	// How big is the blob?
	infoReq := ads.ReadRequest{IGroup: ads.IGrpSymUploadInfo, Size: 8}
	_, infoPayload, err := c.request(ads.CmdRead, infoReq.Encode())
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
	_, blobPayload, err := c.request(ads.CmdRead, blobReq.Encode())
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
	entries, err := symbol.ParseSymbolEntries(rr.Data)
	if err != nil {
		return nil, err
	}

	// Cache by name only: the upload's IOffset is a raw
	// address on TC3; only 0xF003 yields a real handle.
	c.stateMu.Lock()
	for i := range entries {
		e := entries[i]
		entry := e
		c.symInfoByName[e.Name] = &entry
	}
	c.stateMu.Unlock()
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

// ReadSymbol returns the info entry for one symbol.
// Checks cache first (populated by ListSymbols), then
// falls back to 0xF009 if not cached.
func (c *Client) ReadSymbol(name string) (symbol.SymbolEntry, error) {
	// Check cache by name first (populated by ListSymbols).
	c.stateMu.Lock()
	if entry, ok := c.symInfoByName[name]; ok {
		c.stateMu.Unlock()
		return *entry, nil
	}
	c.stateMu.Unlock()

	handle, err := c.CreateHandle(name)
	if err != nil {
		return symbol.SymbolEntry{}, err
	}

	// Check cache by handle.
	c.stateMu.Lock()
	if entry, ok := c.symInfo[handle]; ok {
		c.stateMu.Unlock()
		return *entry, nil
	}
	c.stateMu.Unlock()

	// 0xF009 rides a CmdReadWrite: the NUL-terminated
	// name goes in the write data (AdsDef.h:456).
	rwReq := ads.ReadWriteRequest{
		IGroup:    ads.IGrpSymInfoByNameEx,
		ReadSize:  symbolInfoReadSize,
		WriteSize: uint32(len(name) + 1),
	}
	writeData := append([]byte(name), 0)
	_, respPayload, err := c.requestSplit(ads.CmdReadWrite, rwReq.EncodeHeader(), writeData)
	if err != nil {
		c.invalidateName(name)
		return symbol.SymbolEntry{}, err
	}
	rwr, err := ads.ParseReadWriteResponse(respPayload)
	if err != nil {
		return symbol.SymbolEntry{}, err
	}
	if rwr.Result != 0 {
		c.invalidateName(name)
		return symbol.SymbolEntry{}, ads.Check(rwr.Result, "client.ReadSymbol")
	}
	entries, err := symbol.ParseSymbolEntries(rwr.Data)
	if err != nil {
		return symbol.SymbolEntry{}, err
	}
	if len(entries) == 0 {
		return symbol.SymbolEntry{}, fmt.Errorf("client: no symbol info for %q", name)
	}

	entry := entries[0]
	c.stateMu.Lock()
	c.symInfo[handle] = &entry
	c.symInfoByName[name] = &entry
	c.handleName[handle] = name
	c.stateMu.Unlock()
	return entry, nil
}

// DownloadSymbols registers symbol definitions on the
// target (0xF00A), then clears the symbol caches.
func (c *Client) DownloadSymbols(entries []symbol.SymbolEntry) error {
	blob := symbol.EncodeSymbolEntries(entries)
	req := ads.WriteRequest{IGroup: ads.IGrpSymDownload, Size: uint32(len(blob)), Data: blob}
	_, respPayload, err := c.request(ads.CmdWrite, req.Encode())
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
// fetching it via ReadSymbol when not cached.
func (c *Client) symInfoFor(name string) (symbol.SymbolEntry, error) {
	// Name cache first: avoids a CreateHandle round-trip
	// when ListSymbols already uploaded this symbol.
	c.stateMu.Lock()
	if e, ok := c.symInfoByName[name]; ok {
		c.stateMu.Unlock()
		return *e, nil
	}
	c.stateMu.Unlock()

	handle, err := c.CreateHandle(name)
	if err != nil {
		return symbol.SymbolEntry{}, err
	}
	c.stateMu.Lock()
	e, ok := c.symInfo[handle]
	c.stateMu.Unlock()
	if ok {
		return *e, nil
	}
	return c.ReadSymbol(name)
}

// cachePut records a name→handle pair and its reverse.
func (c *Client) cachePut(name string, handle uint32) {
	c.stateMu.Lock()
	c.handles[name] = handle
	c.handleName[handle] = name
	c.stateMu.Unlock()
}

// invalidateName drops every cache entry for a name;
// called when a name-keyed op fails.
func (c *Client) invalidateName(name string) {
	c.stateMu.Lock()
	delete(c.handles, name)
	delete(c.symInfoByName, name)
	for h, n := range c.handleName {
		if n == name {
			delete(c.handleName, h)
			delete(c.symInfo, h)
		}
	}
	c.stateMu.Unlock()
}

// invalidateHandle drops a handle's cache entries.
// Symbol info by name survives: type/size are stable.
func (c *Client) invalidateHandle(handle uint32) {
	c.stateMu.Lock()
	if name, ok := c.handleName[handle]; ok {
		delete(c.handles, name)
		delete(c.handleName, handle)
	}
	delete(c.symInfo, handle)
	c.stateMu.Unlock()
}
