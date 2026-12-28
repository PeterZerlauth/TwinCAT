# `client/` — synchronous ADS client (detailed roadmap)

> The public API reference lives in [README.md](README.md); this file records
> the design and its history.

A simple blocking client. Dials a router, opens a local AMS port, reads/writes
symbols. **Synchronous by design** — one outstanding request per port, blocking
calls, no callback machinery.

Design rules: flat functions, no closures, `ads` package for all wire work,
errors via `ads.Error` / sentinels. Stdlib only (`net`, `sync`, `time`,
`reflect`).

The client is **target-bound**: `Connect` binds the device every operation
addresses, so **no method takes an `ads.Addr` parameter** any more. The
C-sections below show the current API; the dated sections after C7 record the
original 2026-12-21 design and how it evolved.

---

## C1. `client.go` — Client core

C++ source: `AdsDevice.h/.cpp` (route + port lifecycle), client side of
`AmsRouter.cpp` / `AmsConnection.cpp` (dial + request/response).

```go
type Client struct {
    conn       net.Conn
    reqMu      sync.Mutex  // one outstanding request per client
    stateMu    sync.Mutex  // guards all shared state below
    port       uint16      // local AMS port (0 = no port open)
    netId      ads.NetId   // router's NetId
    targetAddr ads.Addr    // device bound via Connect (zero until then)
    connected  bool        // Connect has bound a target (the only state bool)
    invokeId   uint32      // monotonic, skips 0 (mutated under reqMu)
    handles    map[string]uint32       // name -> handle cache
    handleName map[uint32]string
    symInfo    map[uint32]*ads.SymbolEntry
    rpcInfo    map[rpcKey]*rpcMethodInfo
    notifies   map[uint32]chan ads.Sample
    timeout    time.Duration // per-request deadline
    resp       chan ads.Frame // response frames from the readLoop
    closedCh   chan struct{}  // wakes blocked requests on Close
    closeOnce  sync.Once
}

func Dial(gateway string) (*Client, error)                         // dial router + open port
func DialTimeout(gateway string, d time.Duration) (*Client, error) // Dial with explicit deadline
func NewClient() *Client                                           // unconnected; Connect dials lazily
func (c *Client) Connect(netId string, port uint16) error          // bind the target device
func (c *Client) Timeout() time.Duration
func (c *Client) SetTimeout(d time.Duration) error
func (c *Client) LocalAddr() ads.Addr                              // {netId, port} as the router sees it
func (c *Client) Close() error
```

Internal (single reader goroutine — the one place a goroutine is unavoidable):
```go
func (c *Client) readLoop(conn net.Conn)  // DecodeFrame loop → c.resp
func (c *Client) request(cmd uint16, payload []byte) (ads.Header, []byte, error)
func (c *Client) requestSplit(cmd uint16, pre, data []byte) (ads.Header, []byte, error)
//   1. snapshot conn/netId/port/timeout/targetAddr/connected under stateMu
//   2. ErrClosed if closed; ErrNotConnected if conn == nil || !connected
//   3. build Header{Target: targetAddr, Source: {netId, port}, CmdId: cmd, InvokeId: n}
//   4. EncodeFrameSplit → conn.Write; select on resp / closedCh / timeout
//   5. header ErrorCode first, then payload Result; stale InvokeId is dropped
```
The target address is fetched **inside** `requestSplit` (snapshotted with the
rest of the connection state), so no caller passes an `ads.Addr`. Behaviour
notes (from C++):
- One outstanding request per port per connection (C++ `queue[128]` CAS) —
  `reqMu` + the single `resp` channel enforce this naturally.
- Connect timeout covers all resolved addresses together (C++ `Socket` ctor);
  Go: `net.DialTimeout` is fine, simpler.
- `Dial` accepts `host`, `host:port`; default port = 48898. TCP_NODELAY is set
  on the connection, as the AdsLib reference does.

Tests (`client_test.go` with a fake router in `net.Pipe` or a real
`httptest`-style TCP listener): request/response matching, stale InvokeId
dropped, timeout, connection closed → error, ErrorCode != 0 → `*ads.Error`,
`ErrNotConnected` before `Connect`.

## C2. Port open/close — PortConnect handshake

C++ source: `standalone/AdsLib.cpp` (`AdsPortOpenEx`), `AmsRouter::OpenPort`
(scan 30000..30127), `AmsPort.cpp`.

**Decision (2026-12-21): router-allocated.** The router owns the
30000–30127 client-port namespace, so the client asks it for a port —
the "open port via the router" operation. C++ pairs `AdsPortOpenEx()`
(client API) with the in-process `AmsRouter::OpenPort()` scan; the Go
client first mirrored it as a public `OpenPort()` sending a `CmdOpenPort`
control request.

**Decision (2026-12-26): PortConnect only** (root roadmap scope (b)).
`CmdOpenPort`/`CmdClosePort` are gone from router and client; the 8-byte
PortConnect handshake (magic 0x1000, `ads/portconnect.go`) is the only
port-open mechanism. The router runs the C++ `AmsRouter::OpenPort` scan
(first free slot in 30000..30127) and replies with its NetId + port;
exhaustion returns the no-more-ports error. The client's public
`OpenPort()` was dropped — port open/close is **internal** (deviation 3):
`Connect` goes through `connectRouter()` (dial + `portConnect()` +
readLoop); `Dial`/`DialTimeout` dial the given gateway inline and call
`portConnect()` directly.

```go
func (c *Client) connectRouter() error // dial 127.0.0.1:48898 + open port; no-op once connected
func (c *Client) portConnect() error   // PortConnect handshake; router replies NetId + port
```
Tests: `router/port_test.go` — `TestPortConnectHandshake`,
`TestPortConnectNotUnsolicited`, `TestAllocatePortFirstFree`/`Exhausted`
(the C++ `OpenPort` scan); client side via the Dial/Connect flows (C++
`AdsPortOpenEx` is idempotent per process; here per client one port).

## C3. `symbol.go` — name → handle, symbol listing

C++ source: `SymbolAccess.cpp` (`SymbolAccess::GetSymbolInfo` etc.),
`AdsDevice::GetHandle`.

```go
func (c *Client) CreateHandle(name string) (uint32, error)
//   READ group=IGrpSymHndByName offset=0 payload=name → u32 handle
func (c *Client) DeleteHandle(handle uint32) error
//   group=IGrpSymReleaseHnd
func (c *Client) ListSymbols() ([]ads.SymbolEntry, error)
//   SYM_UPLOADINFO → {count,size}; SYM_UPLOAD → blob; ads.ParseSymbolEntries
func (c *Client) SymbolInfo(name string) (ads.SymbolEntry, error)
//   IGrpSymInfoByNameEx
```
Later additions (see parity remainder below): `DataTypes()`,
`SymbolInfoRaw(name)`, `DownloadSymbols(entries)`.

Handle cache: `map[string]uint32` on Client for repeated access (mirrors
`AdsVariable<T>` caching a handle), plus a reverse `handleName` map and a
`symInfo` cache; invalidate on error and on `Connect`/download.

Tests: against the `server` package's symbol table in an integration test
(see root roadmap milestone 2): CreateHandle known/unknown, ListSymbols count.

## C4. `read.go` — read operations

```go
func (c *Client) ReadAny(name string) (any, error)
//   name → handle + dataType via the symbol-info cache, then ReadByHandle + ads.DecodeValue
func (c *Client) Read(indexGroup, indexOffset, size uint32) ([]byte, error)
func (c *Client) ReadByHandle(handle uint32, size uint32) ([]byte, error)
//   group=IGrpSymValByHnd offset=handle
func (c *Client) ReadByName(name string, size uint32) ([]byte, error)
//   group=IGrpSymValByName offset=0 payload=name
```
Generic typed pair in `value.go` (see below): `ReadValue[T](c, name)`.

Payload: `ads.ReadRequest{IGroup, IOffset, Size}` → response `Result` + data.
On `Result != 0` → return `&ads.Error{Code: Result}`.

Tests: round-trip against fake server; wrong size; unknown symbol error code.

## C5. `write.go` — write operations

```go
func (c *Client) WriteAny(name string, v any) error
//   name → handle + dataType via cache, ads.EncodeValue, then WriteByHandle
func (c *Client) Write(indexGroup, indexOffset uint32, data []byte) error
func (c *Client) WriteByHandle(handle uint32, data []byte) error
func (c *Client) WriteByName(name string, data []byte) error
```
Generic typed pair in `value.go` (see below): `WriteValue[T](c, name, v)`.

Tests: round-trip; write to read-only symbol (if server enforces) → error.

## C6. `state.go` — state read

```go
type State struct { AdsState, DevState uint16 }
func (c *Client) ReadState() (State, error)
//   cmd=CmdReadState, group=IGrpDeviceData offset=0 → {result, adsState, devState}
```
Tests: fake server echoes state.

## C7. `device.go` — device info

```go
type DeviceInfo struct { Name string; Version, Revision uint8; Build uint16 }
func (c *Client) ReadDeviceInfo() (DeviceInfo, error)
//   cmd=CmdReadDeviceInfo → {result, version(4B), name(16B NUL-padded)}
```
Tests: fake server returns known name/version; padding handled.

---

## Deviations from the original sketch (2026-12-22)

The C-sections above now show the current API. These are the design decisions
made during the 2026-12-22 implementation, recorded relative to the original
2026-12-21 sketch (which showed a `dst ads.Addr` on every method and the
pre-redesign names):

1. **Stale responses are discarded, not fatal** (C1). The original sketch said
   "invokeId mismatch → error". The code follows C++ `AmsConnection.cpp`:
   a response whose InvokeId does not match the waiting request is stale —
   the late answer of an already-timed-out request. The waiter drops it and
   keeps waiting until its deadline (`ads.ErrSyncTimeout`). Erroring on the
   first mismatch would break exactly the recovery the timeout exists for.
   Covered by `TestStaleResponseDiscarded`.
2. **Error precedence** (C1 step 5). The header ErrorCode is checked first
   (router errors travel there with an empty payload); the payload Result is
   only parsed and checked when the header code is zero — device errors live
   in the payload and the server leaves the header at 0. Mirrors
   `AmsConnection.cpp:311-315`.
3. **No public `OpenPort`** (C1/C2). The router allocates the port, so there
   is no port-number return; the allocated port and the router's NetId are
   exposed via `LocalAddr()`. Port open/close is internal (`portConnect`).
4. **Client is read-state only** (C6). The `SetState` write-control method
   was removed (2026-12-27); `ReadState` is the only state method now.
5. **`DeviceInfo{Name string; Version, Revision uint8; Build uint16}`** (C7).
   Matches the wire layout and the C++ `AdsVersion` (u8/u8/u16); the original
   sketch's `Version [3]uint16` was wrong.
6. **`WriteByName` resolves name → handle first** (C5). The client
   resolves the handle and writes via `IGrpSymValByHnd` — what the AdsLib
   write path does as well. (The Go server also serves direct
   `IGrpSymValByName` 0xF004 writes since 2026-12-22 — name + NUL + value
   in the write data, a server-defined convention reachable via
   `Write` — but the handle pair remains the grounded path the typed
   client uses.)
7. **`ReadAny(name)` / `WriteAny(name, v)`** (C4/C5) take a symbol *name* and
   resolve handle and data type internally (through the symbol-info cache);
   the raw group/offset variants are `Read`/`Write`/`ReadByHandle`/
   `WriteByHandle`.

## Target-binding redesign (2026-12-22)

The client is target-bound: `Connect(netId string, port uint16) error`
binds the device every operation addresses, so no public method takes an
`ads.Addr` parameter any more. The router-local operations (`LocalAddr`) need
no target. The typed, name-based methods are the primary surface:

```go
c, err := client.NewClient()            // unconnected; Connect dials the router
defer c.Close()
err = c.Connect("127.0.0.1.1.1", 25000) // bind the target device
v, err := c.Read("MAIN.byByte")         // typed read  (native Go value)
err = c.Write("MAIN.byByte", 0xA5)      // typed write (encoded by the symbol type)
```

- `ReadTyped`/`WriteValue` became `Read`/`Write`; the raw group/offset methods
  became `ReadRaw`/`WriteRaw`.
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

The remaining gaps against the C++ AdsLib client surface, all closed:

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

Tests: unit (wire-format assertions for the download
blob, timeout round-trip/rejection/`ErrSyncTimeout`/`ErrClosed`, cache
clear after download, `ErrNotConnected` coverage), ads encoder golden +
round-trip tests, and e2e (download: new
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

Deviations from the phase-2 sketch:

1. **Signature carries `transMode` and `cycleTime`, and returns the
    notification handle.** The ADD wire format requires the trans mode and
    the cycle time, and the caller needs the server-assigned hNotify to
    cancel — the original two-argument form cannot express either.
2. **`DelNotification` exists** for cancellation; the sketch did not
    mention it. An unknown handle still tears the local channel down (the
    server has no such notification either).
3. **Overflow drops the oldest undelivered sample** (ring semantics, like
    the C++ `NotificationDispatcher`): a slow consumer never blocks the
    reader, and samples for unknown handles or malformed pushes are dropped.
4. **Closing the connection does not cancel notifications server-side.** The
    server keeps pushing to the port recorded at ADD time; after a port reopen
    those samples are dropped by the router and the channels stay open but
    silent. Call `DelNotification` before closing, or re-register after
    reopening. `Close` (the connection) closes every channel.
5. **Registration race is documented, not eliminated**: the server starts
    the cycle ticker before it writes the ADD response, so a first-cycle
    push could in theory arrive before the client registers its channel and
    be dropped. The window is microseconds against a ≥1ms cycle floor
    (AdsLib has the same class of race).

## Typed value I/O, arrays, structs, RPC, file & process (post-sketch additions)

Added after the original C1–C7 scope, all target-bound (no `ads.Addr`):

- **`value.go`** — generic `ReadValue[T any](c *Client, name string) (T, error)`
  / `WriteValue[T any](c *Client, name string, v T) error`. `T` is one of the
  11 scalar Go types (bool, int/uint 8–64, float32/64) or `string` (mapped to
  STRING/WSTRING fixed NUL-terminated buffers). The symbol's ADS type and wire
  size are verified to match `T` exactly before any traffic. Structs are *not*
  supported here — use `ReadStruct`/`WriteStruct`.
- **`array.go`** — `ReadArray(name string, elemDT uint32) ([]any, error)` /
  `WriteArray(name string, elemDT uint32, values []any) error`.
- **`struct.go`** — `ReadStruct(name string, fields ...ads.StructField)
  ([]any, error)` / `WriteStruct(name string, fields ...ads.StructField)
  error` for BIGTYPE structs (positional packed members).
- **`rpc.go` / `rpc_struct.go`** — `InvokeRpc(symbolPath, methodName string,
  in, out any) error` takes struct pointers whose fields map positionally
  onto the 0xF00E declaration; declarations are learned via 0xF00E and cached,
  the call rides 0xF00D (CmdReadWrite).
- **`adsfile.go`** — file service (`SysServAccess` equivalent): `OpenFile`,
  `DeleteFile`, `RenameFile`, `FindFirst`, `FindNext`, `Find` (walk).
- **`startprocess.go`** — `StartProcess(application, directory, commandline
  string, hidden bool)` / `SetNumProc(sharedCores uint32)` (opt-in on the
  server side).

## Usability cleanup — API surface & connection file (2026-12-27)

User review of the public client surface; approved 2026-12-27
("cleanup also good") and **implemented 2026-12-27** — all three points done.

- **`connected` is the only state bool.** The C1 listing showed a leftover
  `closed bool`; removed 2026-12-27. Close state is derived from `closedCh`
  via `isClosed()` — never stored.
- **`LocalAddr()` should not be public.** Only consumer outside the package
  is `integration/client/client_test.go`; the request path reads `netId`/`port`
  under `stateMu` directly. Plan: make it `localAddr()`, move the assertions
  in-package. **Approved.**
- **`Dial`/`DialTimeout` duplicate the connect sequence, not the feature.**
  They are *not* redundant with `NewClient()`+`Connect()`: they take an
  explicit gateway address and `DialTimeout` an initial per-request timeout,
  while `connectRouter` hardcodes `127.0.0.1:48898` + `ads.DefaultTimeout`.
  What is duplicated is the dial + TCP_NODELAY + `portConnect` + readLoop
  sequence, which exists twice (inline in `DialTimeout`, and in
  `connectRouter`). Chosen: fold the shared sequence into one helper used by
  both paths, keep both entry points (14 call sites in `benchmark/` and
  `integration/` use them). **Approved.**
- **New `connection.go`.** Move the dial/port lifecycle — `connectRouter`,
  `portConnect`, `readLoop`, and whichever of `Dial`/`DialTimeout` survive —
  out of `client.go` (struct + request core stay). Pure reorganisation apart
  from the API points above. **Approved.**

## Test layout — unit tests in client/test/ (done 2026-12-27)

Executed. Final shape:

- **12 black-box files** live in `client/test/` as `package client_test`:
  `adsfile`, `api_device`, `api_error`, `api_rw`, `api_symbol`, `api`,
  `array`, `rpc`, `startprocess`, `struct`, `value`, `value_typed`.
- **Scaffolding** is duplicated minimally in `client/test/helpers_test.go`
  (`mustTestNetId`, `fakeResp`, `newFakeClient`, `silentHandler`,
  `readDataPayload`, `parseReadReq`, `parseReadWriteReq`, `handleLookupReq`,
  `resultPayload`, `symbolInfoReadSize`, `testParamInfo`). The fake is a TCP
  listener answering scripted frames; clients attach through the public
  `DialTimeout` — no exported test hooks, no internal package.
- **White-box files stay in `client/`:** `client_test.go` (pipe fake,
  `newClient`, `localAddr`, `stateMu`/`notifies` assertions, dial family),
  `notify_test.go` (`newPushFake`, `portConnect`, `readLoop`), and
  `benchmark_test.go` (uses the internal `c.request`).
- Tests needing unexported internals stay in-package:
  `TestRequestWriteFailure`, `TestReadLoopExitsOnCloseWhileBlocked`,
  `TestConnectClearsOldTargetState`, `TestDialAndDialTimeout`,
  `TestNewClient` (+ the `startTCPRouter` helper).
- Verification: `gofmt`, `go vet`, `go test -race -count=1 ./client/...`,
  staticcheck, golangci-lint, full suite + cxx harness — all green.

## C#-parity rename plan (2026-12-28)

User review after the C# `AdsConnection` vs. Go `client.Client` API
comparison: align Go's naming with the Beckhoff C# stack where the semantics
match. The project is pre-1.0 (`0.5.0-pre`), so these are clean renames — no
deprecation shims — following the precedent of the 2026-12-22
`ReadGroup`/`WriteGroup` → `ReadRaw`/`WriteRaw` rename. **Ordered by
dependency** (Go has no method overloading, so the `Read`/`Write` names must
be free before the raw pair can take them):

1. **`Read(name)` → `ReadAny(name)` and `Write(name, v)` → `WriteAny(name, v)`.**
   **Done 2026-12-28.**
   C# parity: `ReadAny(path, type, args?)` is the dynamic-type read. The
   `Write` rename is the forced companion — Go cannot carry two `Write`
   methods, and `WriteAny` keeps symmetry with `ReadAny` (C#'s object-typed
   write is `WriteValue(path, object)`, a name Go's scalar-only generic
   `WriteValue[T]` already occupies).
2. **`SymbolInfo(name)` → `ReadSymbol(name)`.** **Done 2026-12-28.**
   C# parity: `ReadSymbol(name)`
   returns `IAdsSymbol`; Go keeps its `ads.SymbolEntry` return (name aligned,
   type Go-native). Internal consumers (typed read/write resolution,
   `symInfoFor` in array/struct I/O, the benchmark sweep) follow.
3. **Add `ReadDataType(typeName string)`** — new, independent of the renames.
   C# parity: `ReadDataType(typeName)` returns `IDataType` for one data type.
   Go has no per-type wire read today — `DataTypes()` only derives the
   distinct type codes from the upload blob. The wire mechanism (index group,
   payload) gets pinned down at implementation time against the vendored C++
   AdsLib reference and real TwinCAT.
4. **`ReadRaw` → `Read` and `WriteRaw` → `Write`** — after step 1 frees the
   names. **Done 2026-12-28.** The payoff of the sequence: wire work reads
   `c.Read(ig, io, …)` (C# parity: `Read(ig, io, buffer)`), typed work reads
   `c.ReadAny(name)`. The companion `ReadRawInto` → `ReadInto` landed with
   this step but was removed the same day — the raw group/offset Into variant
   proved unnecessary; the `ByHandle`/`ByName` Into variants remain. The
   `ByHandle`/`ByName` read/write variants keep their explicit names — the
   Go idiom is separate names where C# uses overloads.

All call sites (`benchmark/`, `integration/`, `cmd/adsclient`, the client
README API reference) update in the same commits as each rename.

## Explicitly NOT in `client/` (for now)
- TLS (router/server-side only for now), async/multi-request pipelining.

## Deliverables & order
1. `client.go` + fake-router tests (request/response core)
2. `port.go`
3. `read.go` / `write.go` / `state.go` / `device.go` / `symbol.go`
4. Integration test: client ↔ `server` package over real TCP (milestone 2).
5. Full API Validation: End-to-end tests using an in-process Router, Server,
    and Client to exercise all public API methods (Read, Write, State, etc.)
    and verifying the server's internal symbol table state.

Estimated size: ~600–800 lines including tests.
