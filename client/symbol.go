package client

import (
	"encoding/binary"
	"fmt"
	"log"
	"sort"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// symbolInfoReadSize is the read size requested for single-symbol info
// (0xF009). Entries are small (30-byte header + three strings); the server
// clamps to the real length, so a generous size is safe and avoids a second
// round-trip to learn it.
const symbolInfoReadSize = 1 << 16

// GetHandle resolves a symbol name to its handle (index group 0xF003,
// IGrpSymHndByName): a READ whose payload is the 12-byte request header
// followed by the name; the response data is the u32 handle.
//
// Successful lookups are cached (name→handle plus the reverse handle→name
// map); a failed lookup invalidates any cached entry for the name, since a
// stale handle is the usual cause. Handles are port-scoped: they are
// dropped when the port closes.
func (c *Client) GetHandle(name string) (uint32, error) {
	log.Printf("[ADS] GetHandle: name=%q", name)

	if name == "" {
		return 0, fmt.Errorf("client: empty symbol name")
	}

	// Check handle cache.
	c.cacheMu.Lock()
	h, ok := c.handles[name]
	c.cacheMu.Unlock()

	if ok {
		log.Printf("[ADS] GetHandle: cache hit name=%q handle=0x%08X", name, h)
		return h, nil
	}

	log.Printf("[ADS] GetHandle: cache miss name=%q", name)

	// Symbol name with NULL terminator.
	writeData := append([]byte(name), 0)

	// ADS ReadWrite: Get Symbol Handle by Name.
	data, err := c.ReadWrite(
		ads.IGrpSymHndByName,
		0,
		4,
		writeData,
	)
	if err != nil {
		log.Printf("[ADS] GetHandle: ReadWrite failed: %v", err)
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

	log.Printf("[ADS] GetHandle: success name=%q handle=0x%08X", name, handle)

	return handle, nil
}

// ReleaseHandle frees a symbol handle on the server (index group 0xF006,
// IGrpSymReleaseHnd; the handle travels in the write data at offset 0) and
// drops every cache entry for it. Releasing an unknown handle returns the
// server's error; the caches are invalidated either way.
func (c *Client) ReleaseHandle(handle uint32) error {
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
		return ads.Check(wr.Result, "client.ReleaseHandle")
	}
	c.invalidateHandle(handle)
	return nil
}

// ListSymbols returns the server's whole symbol table (index groups 0xF00C
// then 0xF00B): first the upload info {count, blobSize}, then the blob,
// which is walked into ads.SymbolEntry values. Every entry is cached
// (name→handle, handle→name, handle→info), so later Read/Write calls need
// no extra round-trips.
//
// count and blobSize are snapshots: the table may change between the two
// reads, so the entry list — not count — is authoritative.
func (c *Client) ListSymbols() ([]ads.SymbolEntry, error) {
	dst, err := c.target()
	if err != nil {
		return nil, err
	}
	// Step 1: how big is the blob?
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

	// Step 2: fetch the blob (empty table → empty blob, no entries).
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

// DataTypes returns the distinct data type codes of every symbol on the
// target, sorted ascending. There is no standard index group that lists
// the protocol's data types, so this is derived from the symbol table
// (one upload round-trip, same as ListSymbols): it answers "which types
// occur on this device", not "which types the protocol defines" — use
// ads.DataTypeName to render the codes.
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

// SymbolInfo returns the info entry for one symbol (index group 0xF009,
// IGrpSymInfoByNameEx): resolve the handle, then READ the entry blob and
// parse the single ads.SymbolEntry from it. The entry is cached under the
// handle for typed reads/writes.
func (c *Client) SymbolInfo(name string) (ads.SymbolEntry, error) {
	dst, err := c.target()
	if err != nil {
		return ads.SymbolEntry{}, err
	}
	handle, err := c.GetHandle(name)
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

// SymbolInfoRaw reads the info blob for one symbol (index group 0xF009,
// IGrpSymInfoByNameEx) as a single round-trip, without the handle lookup
// SymbolInfo performs and without touching the caches — the wire-level
// counterpart of SymbolInfo. The blob holds exactly one ads.SymbolEntry;
// parse it with ads.ParseSymbolEntries.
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

// DownloadSymbols registers symbol definitions on the target device
// (index group 0xF00A, IGrpSymDownload) — the client-side counterpart of
// the symbol download a TwinCAT project performs when it activates
// configuration. The wire carries definitions, not values: on the server
// each new symbol starts zero-initialized at its declared size, and a name
// that already exists is updated in place (handle stable). After a
// successful download the client's symbol caches are cleared — a
// re-registration may have changed a symbol's type, size or writability.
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

// symInfoFor returns the symbol info for name, fetching it via SymbolInfo
// when not cached. Read/Write use it to learn the dataType and size
// without a round-trip per access.
func (c *Client) symInfoFor(name string) (ads.SymbolEntry, error) {
	handle, err := c.GetHandle(name)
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

// cachePut records a name→handle resolution and its reverse.
func (c *Client) cachePut(name string, handle uint32) {
	c.cacheMu.Lock()
	c.handles[name] = handle
	c.handleName[handle] = name
	c.cacheMu.Unlock()
}

// invalidateName drops every cache entry for a symbol name (handles,
// reverse map, info). Called when a name-keyed op fails — a stale handle is
// the usual cause.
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

// invalidateHandle drops every cache entry for a handle, using the reverse
// map to find the name it belonged to.
func (c *Client) invalidateHandle(handle uint32) {
	c.cacheMu.Lock()
	if name, ok := c.handleName[handle]; ok {
		delete(c.handles, name)
		delete(c.handleName, handle)
	}
	delete(c.symInfo, handle)
	c.cacheMu.Unlock()
}
