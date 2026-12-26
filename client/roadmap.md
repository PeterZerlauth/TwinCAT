# `client/` — synchronous ADS client (detailed roadmap)

A simple blocking client. Dials a router, opens a local AMS port, reads/writes
symbols. **Synchronous by design** — one outstanding request per port, blocking
calls, no callback machinery.

Design rules: flat functions, no closures, `ads` package for all wire work,
errors via `ads.Error` / sentinels. Stdlib only (`net`, `sync`, `time`).

---

## C1. `client.go` — Client core

C++ source: `AdsDevice.h/.cpp` (route + port lifecycle), client side of
`AmsRouter.cpp` / `AmsConnection.cpp` (dial + request/response).

```go
type Client struct {
    conn     net.Conn
    mu       sync.Mutex
    port     uint16          // local AMS port (0 = not open)
    netId    ads.NetId       // local NetId (router's NetId)
    invokeId uint32          // monotonic, skips 0
    resp     chan *adsResponse // reader goroutine pushes here
    timeout  time.Duration   // per-request timeout (default 5s, like C++ tmms)
    closed   chan struct{}
}

func Dial(gateway string) (*Client, error)   // gateway "host" or "host:port", default port 48898
func (c *Client) OpenPort() (uint16, error)  // ask router for a port 30000+ (see C2)
func (c *Client) ClosePort() error
func (c *Client) Close() error
func (c *Client) LocalAddr() ads.Addr        // {netId, port} — source for requests
```

Internal (single reader goroutine — the one place a goroutine is unavoidable):
```go
type adsResponse struct { hdr ads.Header; payload []byte }
func (c *Client) readLoop()  // DecodeFrame loop → c.resp <- r
func (c *Client) request(dst ads.Addr, cmd uint16, payload []byte) (ads.Header, []byte, error)
//   1. build Header{Target: dst, Source: LocalAddr(), CmdId: cmd, StateFlags: Request, InvokeId: n}
//   2. EncodeFrame → conn.Write (mutex-guarded)
//   3. select on c.resp / c.closed / time.After(timeout)
//   4. verify hdr.InvokeId == n and hdr.StateFlags == Response; return ErrorCode as error if != 0
```
Behaviour notes (from C++):
- One outstanding request per port per connection (C++ `queue[128]` CAS) —
  the mutex + single `resp` channel enforces this naturally.
- Connect timeout covers all resolved addresses together (C++ `Socket` ctor);
  Go: `net.DialTimeout` is fine, simpler.
- `Dial` accepts `host`, `host:port`; default port = 48898.

Tests (`client_test.go` with a fake router in `net.Pipe` or a real
`httptest`-style TCP listener): request/response matching, invokeId mismatch →
error, timeout, connection closed → error, ErrorCode != 0 → `*ads.Error`.

## C2. `port.go` — port open/close

C++ source: `standalone/AdsLib.cpp` (`AdsPortOpenEx`), `AmsRouter::OpenPort`
(scan 30000..30127), `AmsPort.cpp`.

**Decision (2026-12-21): router-allocated.** The router owns the
30000–30127 client-port namespace, so the client asks it for a port via a
small control request (private cmdId `CmdOpenPort`, see ads A3). The router
performs the C++ `AmsRouter::OpenPort` scan (first free slot in 30000..30127)
and replies with the port number; on exhaustion it returns the
no-more-ports error. This matches C++ `AdsPortOpenEx` semantics without any
client-side probing or races.

```go
func (c *Client) openPortViaRouter() (uint16, error)
// sends CmdOpenPort {netId}; router replies {result uint32, port uint16}
```
Tests: with fake router — port returned, port-exhausted error, double-open
returns same port (C++ `AdsPortOpenEx` is idempotent per process; here per
client it's one port).

## C3. `symbol.go` — name → handle, symbol listing

C++ source: `SymbolAccess.cpp` (`SymbolAccess::GetSymbolInfo` etc.),
`AdsDevice::GetHandle`.

```go
func (c *Client) CreateVariableHandle(dst ads.Addr, name string) (uint32, error)
//   READ group=IGrpSymHndByName offset=0 payload=name → u32 handle
func (c *Client) DeleteVariableHandle(dst ads.Addr, handle uint32) error
//   group=IGrpSymReleaseHnd
func (c *Client) ListSymbols(dst ads.Addr) ([]ads.SymbolEntry, error)
//   SYM_UPLOADINFO → {count,size}; SYM_UPLOAD → blob; ads.ParseSymbolEntries
func (c *Client) SymbolInfo(dst ads.Addr, name string) (ads.SymbolEntry, error)
//   IGrpSymInfoByNameEx
```
Handle cache: optional `map[string]uint32` on Client for repeated access
(mirrors `AdsVariable<T>` caching a handle). Keep it simple: cache in
`Client`, invalidate on error.

Tests: against the `server` package's symbol table in an integration test
(see root roadmap milestone 2): CreateVariableHandle known/unknown, ListSymbols count.

## C4. `read.go` — read operations

```go
func (c *Client) Read(dst ads.Addr, group, offset, size uint32) ([]byte, error)
func (c *Client) ReadByHandle(dst ads.Addr, handle uint32, size uint32) ([]byte, error)
//   group=IGrpSymValByHnd offset=handle
func (c *Client) ReadByName(dst ads.Addr, name string) ([]byte, error)
//   group=IGrpSymValByName offset=0 payload=name
func (c *Client) ReadTyped(dst ads.Addr, group, offset uint32) (any, error)
//   Read + ads.DecodeValue using the symbol's dataType (from cache/ListSymbols)
```
Payload: `ads.ReadRequest{IGroup, IOffset, Size}` → response `Result` + data.
On `Result != 0` → return `&ads.Error{Code: Result}`.

Tests: round-trip against fake server; wrong size; unknown symbol error code.

## C5. `write.go` — write operations

```go
func (c *Client) Write(dst ads.Addr, group, offset uint32, data []byte) error
func (c *Client) WriteByHandle(dst ads.Addr, handle uint32, data []byte) error
func (c *Client) WriteByName(dst ads.Addr, name string, data []byte) error
func (c *Client) WriteValue(dst ads.Addr, name string, v any) error
//   ads.EncodeValue(v) → WriteByName (dataType from symbol info)
```
Tests: round-trip; write to read-only symbol (if server enforces) → error.

## C6. `state.go` — state read/write

```go
type State struct { AdsState, DevState uint16 }
func (c *Client) GetState(dst ads.Addr) (State, error)
//   cmd=CmdReadState, group=IGrpDeviceData offset=0 → {result, adsState, devState}
func (c *Client) SetState(dst ads.Addr, s State) error
//   cmd=CmdWriteControl group=IGrpDeviceData offset=0 payload={adsState,devState,len}
```
Tests: fake server echoes state; SetState round-trip.

## C7. `device.go` — device info

```go
type DeviceInfo struct { Name string; Version [3]uint16 } // version u8/u8/u16 per C++ AdsVersion
func (c *Client) ReadDeviceInfo(dst ads.Addr) (DeviceInfo, error)
//   cmd=CmdReadDeviceInfo → {result, version(4B), name(16B NUL-padded)}
```
Tests: fake server returns known name/version; padding handled.

---

## Deviations from this roadmap (2026-12-22)

The implementation is complete and verified (fake-router unit tests plus the
client ↔ router ↔ server integration test, green under `-race`). Where the
code differs from the sketches above:

1. **Stale responses are discarded, not fatal** (C1). The sketch says
   "invokeId mismatch → error". The code follows C++ `AmsConnection.cpp`:
   a response whose InvokeId does not match the waiting request is stale —
   the late answer of an already-timed-out request. The waiter drops it and
   keeps waiting until its deadline (`ads.ErrSyncTimeout`). Erroring on the
   first mismatch would break exactly the recovery the timeout exists for.
   Covered by `TestStaleResponseDiscarded`.
2. **Error precedence** (C1 step 4). The header ErrorCode is checked first
   (router errors travel there with an empty payload); the payload Result is
   only parsed and checked when the header code is zero — device errors live
   in the payload and the server leaves the header at 0. Mirrors
   `AmsConnection.cpp:311-315`.
3. **`OpenPort() error`** (C1/C2). The router allocates the port, so the
   call returns no port number; the allocated port and the router's NetId
   are exposed via `LocalAddr()`. OpenPort is idempotent per connection
   (the router answers again with the connection's port).
4. **`SetState(adsState, devState uint16)`** (C6). Explicit wire-level
   arguments rather than a `State` struct (`State` is what `GetState`
   returns).
5. **`DeviceInfo{Name string; Version, Revision uint8; Build uint16}`** (C7).
   Matches the wire layout and the C++ `AdsVersion` (u8/u8/u16); the
   sketch's `Version [3]uint16` was wrong.
6. **`WriteByName` resolves name → handle first** (C5). The client
   resolves the handle and writes via `IGrpSymValByHnd` — what the AdsLib
   write path does as well. (The Go server also serves direct
   `IGrpSymValByName` 0xF004 writes since 2026-12-22 — name + NUL + value
   in the write data, a server-defined convention reachable via
   `WriteRaw` — but the handle pair remains the grounded path the typed
   client uses.)
7. **`Read(name)` / `Write(name, v)`** (C4/C5) take a symbol *name* and
   resolve handle and data type internally (through the symbol-info cache);
   the sketch's raw group/offset variants remain available as
   `ReadRaw`/`WriteRaw`/`ReadByHandle`/`WriteByHandle`. (The typed pair
   was named `ReadTyped`/`WriteValue` until the target-binding redesign
   below.)

## Target-binding redesign (2026-12-22)

The client is target-bound: `Connect(netId string, port uint16) error`
binds the device every operation addresses, so no public method takes an
`ads.Addr` parameter any more. The internal `request(dst, cmd, payload)`
plumbing and the router-local operations (`OpenPort`, `ClosePort`,
`LocalAddr`) are unchanged — they need no target. The typed, name-based
methods are the primary surface:

```go
c, err := client.NewClient()            // dial the local router, open a port
defer c.Close()
err = c.Connect("127.0.0.1.1.1", 25000) // bind the target device
v, err := c.Read("MAIN.byByte")         // typed read  (native Go value)
err = c.Write("MAIN.byByte", 0xA5)      // typed write (encoded by the symbol type)
```

- `ReadTyped`/`WriteValue` became `Read`/`Write`; the sketch's raw
  group/offset methods became `ReadRaw`/`WriteRaw`.
- The raw pair was renamed `ReadGroup`/`WriteGroup` → `ReadRaw`/`WriteRaw`
  on 2026-12-22 (user suggestion, high priority — roadmap.md), with
  `indexGroup`/`indexOffset` parameter names matching the C++ AdsLib
  convention.
- Device operations fail with `ErrNotConnected` until `Connect` has bound a
  target; `Connect` after `Close` returns `ErrClosed`.
- Re-`Connect` switches targets and drops everything bound to the old one —
  the symbol/handle caches and all live notifications (cached handles would
  silently address the new device's table otherwise).

## Atomic read/write (CmdReadWrite, 0x09)

Implemented in `readwrite.go`: `ReadWrite(group, offset, readSize,
writeData)` is the raw one-round-trip read+write — the Go counterpart of
`AdsSyncReadWriteReqEx2`, with the read buffer as the returned slice
instead of a caller-allocated one — and `ReadWriteByHandle(handle,
readSize, writeData)` addresses `IGrpSymValByHnd` (0xF005), where the Go
server applies write-then-read atomically under one table lock. The Go
client has no typed `ReadWrite` yet: the name-based `Write` stays a plain
write, so a typed atomic pair would need a read-type/write-type split the
symbol entry does not carry.

## Client API parity remainder (2026-12-22)

The last three gaps against the C++ AdsLib client surface, all closed:

- **`SetState(adsState, devState, data ...byte)`** — variadic control-data
  buffer after the 8-byte write-control header, the counterpart of
  `AdsSyncWriteControlReqEx` (`AdsSyncWriteControlReq` keeps working
  unchanged: no data, dataLen=0 on the wire).
- **`DownloadSymbols(entries []ads.SymbolEntry)`** — client-side symbol
  download against `IGrpSymDownload` (0xF00A): the encoded blob goes to
  offset 0, and a successful download clears the handle/symbol caches (a
  re-registration may change type, size or writability; handles stay
  stable). The blob encoding lives in `ads` now — `EncodeSymbolEntry` /
  `EncodeSymbolEntries`, the exact inverse of `ParseSymbolEntries` — and
  the server's upload encoder delegates to it, so upload and download
  share one source of truth (golden-byte tests still green).
- **`Timeout()` / `SetTimeout(d)`** — per-request deadline get/set, the
  counterparts of `AdsSyncGetTimeoutEx` / `AdsSyncSetTimeoutEx`. Both are
  purely client-side (the C++ router keeps a per-port timeout table; there
  is no wire command). `SetTimeout` rejects non-positive durations and
  reports `ErrClosed` after `Close`; `request` reads the deadline once per
  request, so in-flight requests keep the deadline they started with.

Tests: unit (wire-format assertions for the data buffer and the download
blob, timeout round-trip/rejection/`ErrSyncTimeout`/`ErrClosed`, cache
clear after download, `ErrNotConnected` coverage), ads encoder golden +
round-trip tests, and e2e (SetState-with-data acceptance, download: new
symbol zero-initialized and listable, read-only flag denies writes,
same-size re-download keeps the value, size mismatch fails the whole
download).

## Device notifications (phase 2)

Implemented in `notify.go`: `Notifications(name, transMode, cycleTime)
(uint32, <-chan ads.Sample, error)` registers a symbol watch (CmdAddDevNote
0x06), the server pushes samples (CmdDevNote 0x08) that the readLoop routes
by cmdId before response handling and `dispatchPush` demultiplexes to the
per-notification channel by the sample's hNotify, and
`DelNotification(handle) error` cancels (CmdDelDevNote 0x07).
`ads.Sample` carries the push timestamp, the notification handle and the raw
value bytes. Verified end to end (ONCHA via writes, SERVERCYCLE ticking,
error propagation, close/del channel teardown) under `-race`.

Deviations from the phase-2 sketch (`Notifications(dst, name)
<-chan ads.Sample`):

1. **Signature carries `transMode` and `cycleTime`, and returns the
   notification handle.** The ADD wire format requires the trans mode and
   the cycle time, and the caller needs the server-assigned hNotify to
   cancel — the sketch's two-argument form cannot express either.
2. **`DelNotification` exists** for cancellation; the sketch did not
   mention it. An unknown handle still tears the local channel down (the
   server has no such notification either).
3. **Overflow drops the oldest undelivered sample** (ring semantics, like
   the C++ `NotificationDispatcher`): a slow consumer never blocks the
   reader, and samples for unknown handles or malformed pushes are dropped.
4. **`ClosePort` does not cancel notifications.** The server keeps pushing
   to the port recorded at ADD time; after a port reopen those samples are
   dropped by the router and the channels stay open but silent. Call
   `DelNotification` before `ClosePort`, or re-register after reopening.
   `Close` (the connection) closes every channel.
5. **Registration race is documented, not eliminated**: the server starts
   the cycle ticker before it writes the ADD response, so a first-cycle
   push could in theory arrive before the client registers its channel and
   be dropped. The window is microseconds against a ≥1ms cycle floor
   (AdsLib has the same class of race).

## Explicitly NOT in `client/` (for now)
- File access (`SysServAccess` equivalent), TLS, async/multi-request pipelining.

## Deliverables & order
1. `client.go` + fake-router tests (request/response core)
2. `port.go`
3. `read.go` / `write.go` / `state.go` / `device.go` / `symbol.go`
4. Integration test: client ↔ `server` package over real TCP (milestone 2).
5. Full API Validation: End-to-end tests using an in-process Router, Server,
   and Client to exercise all public API methods (Read, Write, State, etc.)
   and verifying the server's internal symbol table state.

Estimated size: ~600–800 lines including tests.