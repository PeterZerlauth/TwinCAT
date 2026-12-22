# `server/` — ADS server (detailed roadmap)

Serves an in-memory symbol table over ADS. **Net-new** — the C++ library has
no server; this implements the *request side* of the protocol that a TwinCAT
PLC runtime provides. Registers a port with the router (or is served directly
by it) and answers READ/WRITE/etc. frames.

Design rules: flat, no closures, state guarded by one mutex, stdlib only.

---

## S1. `server.go` — Server core

```go
type Server struct {
    name    string              // device name (READDEVICEINFO), e.g. "TESTSERVER"
    mu      sync.Mutex
    table   *SymbolTable        // S2
    state   State               // adsState/devState (READSTATE/WRITECONTROL)
    port    uint16              // assigned AMS port (851-style for PLC-like)
    netId   ads.NetId           // router's NetId (set at registration)
}

func NewServer(name string) *Server
func (s *Server) State() State
// Registration is handled in S5 via Register(conn net.Conn)
```

`State`:
```go
type State struct { AdsState, DevState uint16 }
// ADSSTATE values (AdsDef.h): INVALID=0, IDLE=1, RESET=2, INIT=3, START=4, RUN=5, STOP=6, SAVECFG=7, LOADCFG=8, POWERFAILURE=9, POWERGOOD=10, ERROR=11, SHUTDOWN=12, SUSPEND=13, RESUME=14, CONFIG=15, RECONFIG=16.
// DEVSTATE: no enum in the vendored reference — the old list (INVALID=0, RESET=1, BOOT=2, INIT=3, PREOP=4, SAFEOP=8, OP=0x10) is marked unverified TwinCAT convention, check the Beckhoff info system before relying on it.
```
State machine: minimal — **DECIDED (2026-12-21)**:
- The server starts in `StateConfig` (15). After a successful router
  registration (S5 step 3) it flips to `StateRun` (5) automatically, so a
  registered server looks live to clients immediately.
- `CmdWriteControl` accepts **any** AdsState/DevState < 20 and stores it
  (result 0) — no transition validation. The full TwinCAT state machine
  (legal transitions, errors) is out of scope and can be added later
  without breaking clients.

State-value constraint: both values must be < 20 (`ADSSTATE_MAXSTATES`) — the
C++ client's `GetState` throws `std::out_of_range` otherwise (AdsDevice.cpp:123).
The C++ reference types *both* states as `ADSSTATE`
(`AdsDeviceState{ADSSTATE ads; ADSSTATE device}`, AdsDevice.h:32) — there is
no separate DEVSTATE enum anywhere in the vendored reference.

## S2. `symboltable.go` — in-memory symbol store

The heart of the server. C++ counterpart: what a PLC runtime maintains
internally; the *client-visible* shape is defined by `SymbolAccess.cpp`
(upload blob) and `AdsDef.h` (index groups).

```go
type Symbol struct {
    Name     string
    DataType uint32   // ads.DTBool, DTInt, ...
    Value    []byte   // little-endian wire bytes
    Writable bool
    Flags    uint32   // ADS symbol flags: bit5 = READONLY (ADSSYMBOLFLAG_READONLY, AdsDef.h:450); set/clear per Writable. Other bits: 0=PERSISTENT, 1=BITVALUE, 2=REFERENCETO, 3=TYPEGUID, 4=TCCOMIFACEPTR
    Handle   uint32   // assigned at Add time (1-based index)
}

type SymbolTable struct {
    mu      sync.Mutex
    symbols map[string]*Symbol   // name → symbol
    order   []*Symbol            // insertion order = handle order
}

func (t *SymbolTable) Add(name string, dataType uint32, value []byte, writable bool) (*Symbol, error)
func (t *SymbolTable) Get(name string) (*Symbol, error)          // ErrSymbolNotFound
func (t *SymbolTable) GetByHandle(h uint32) (*Symbol, error)
func (t *SymbolTable) Release(h uint32) error                     // no-op ok (handles are stable here)
func (t *SymbolTable) Set(name string, value []byte) error        // respects Writable
func (t *SymbolTable) UploadInfo() (count uint32, size uint32)    // SYM_UPLOADINFO
func (t *SymbolTable) UploadBlob() ([]byte, error)                // SYM_UPLOAD
func (t *SymbolTable) InfoByName(name string) ([]byte, error)     // SYM_INFOBYNAMEEX entry
```

`UploadBlob` format (must match `ads.ParseSymbolEntries` — single source of
truth in `ads/symbol.go`): per symbol, 30B AdsSymbolEntry header (6×u32 + 3×u16,
ref standalone/AdsDef.h:462) + NUL-terminated name/type/comment strings;
`entryLength` = total entry size; `iGroup` = `IGrpSymValByHnd` (0xF005),
`iOffs` = handle.

Array elements (e.g. `MAIN.byByte[4]`) are treated as individual symbols in the
table, each with its own entry (ref AdsDevice.cpp:74) — no offset-within-value
reads are required for v1.

The blob's `iGroup`/`iOffs` values are **our own convention**, not a verified
TwinCAT fact (the C++ comment on `AdsSymbolEntry.iGroup` says "input, output
etc."; real-TwinCAT blob values are not in this repo). But the convention must
be **functionally self-consistent**: `SymbolAccess::Read/Write`
(SymbolAccess.cpp:174,313) reads and writes values via the blob's
`(iGroup, iOffs)` — it never falls back to name-based groups after upload.
So whatever the server announces in the blob (0xF005 + handle) its value
handler must accept at runtime, not just round-trip through
`ads.ParseSymbolEntries`. (Beckhoff's own docs recommend handle-based access
over blob addresses — but AdsLib uses them, so we must support them.)

### Data type codes (official ADSDATATYPEID table)

Source: TwinCAT 2 ADS manual §4.7.1, TwinCAT 3 `Tc2_Utilities` ADSDATATYPEID,
TwinCAT.Ads `AdsDatatypeId` — all three identical; `SymbolAccess.cpp`'s
switch agrees. **BOOL is ADST_BIT = 0x21 — there is no data type code 0x01**
(the port originally had `DTBool = 0x01`, fixed 2026-12-21; guarded by
`TestDataTypesMatchADSDATATYPEID`).

| Code | Constant | PLC type | | Code | Constant | PLC type |
|---|---|---|---|---|---|---|
| 0x00 | `DTVoid` | — | | 0x14 | `DTLInt` | LINT |
| 0x02 | `DTInt` | INT | | 0x15 | `DTLWord` | LWORD/ULINT |
| 0x03 | `DTDInt` | DINT | | 0x1E | `DTString` | STRING |
| 0x04 | `DTReal` | REAL | | 0x1F | `DTWString` | WSTRING |
| 0x05 | `DTLReal` | LREAL | | 0x21 | `DTBool` | **BOOL (ADST_BIT)** |
| 0x10 | `DTSInt` | SINT | | 0x41 | `DTBigType` | struct/array/user type |
| 0x11 | `DTByte` | BYTE | | | | |
| 0x12 | `DTWord` | WORD | | | | |
| 0x13 | `DTDWord` | DWORD | | | | |

v1 server symbols use only the integer/real/bool codes; `ads.EncodeValue` /
`ads.DecodeValue` support SINT and LINT as of the 2026-12-21 fix. STRING /
WSTRING / BIGTYPE have constants but no encode/decode yet — per the
`SYMINFOSTRUCT` doc, real TwinCAT reports *all* structs/arrays/user types as
BIGTYPE (0x41) and distinguishes them only via the type-name string; v1
exposes array elements as individual symbols, so BIGTYPE never appears.

Handle semantics decision: **stable handles = insertion-order index** (simple,
no free-list). Real TwinCAT recycles handles; we don't need to for v1.

Tests: add/get/release; duplicate name → error; upload blob round-trips
through `ads.ParseSymbolEntries`; Set on read-only → error.

## S3. `handler.go` — command handling

Implements `router.FrameHandler` (see router/roadmap R2):

```go
func (s *Server) HandleFrame(src ads.Addr, hdr ads.Header, payload []byte) (ads.Header, []byte, error)
// dispatch on hdr.CmdId:
```

| cmdId | behaviour |
|-------|-----------|
| `CmdRead` (0x02) | parse `ReadRequest`; switch on IGroup (below); return `{Result, ReadLength, data}` |
| `CmdWrite` (0x03) | parse `WriteRequest`; switch on IGroup; return `{Result}` |
| `CmdReadWrite` (0x09) | parse `ReadWriteRequest`; do read+write atomically (one lock); return `{Result, ReadSize, data}` |
| `CmdReadState` (0x04) | return `{Result, AdsState, DevState}` |
| `CmdWriteControl` (0x05) | parse `WriteControlRequest`; set state; return `{Result}` |
| `CmdReadDeviceInfo` (0x01) | return `{Result, version, name}` (S4) |
| `CmdAddDevNote` (0x06) | phase 2: allocate handle, return it |
| `CmdDelDevNote` (0x07) | phase 2 |
| unknown | `{Result: ErrServiceNotSupported}` |

Index-group dispatch for READ/WRITE:
| IGroup | behaviour |
|--------|-----------|
| `IGrpSymHndByName` (0xF003) | payload = name → `{Result: 0, data: u32 handle}` |
| `IGrpSymValByName` (0xF004) | payload = name → value bytes |
| `IGrpSymValByHnd` (0xF005) | offset = handle → value bytes |
| `IGrpSymReleaseHnd` (0xF006) | offset = handle → ok |
| `IGrpSymInfoByNameEx` (0xF009) | payload = name → symbol entry blob |
| `IGrpSymUploadInfo` (0xF00C) | → `{Result, nSymbols u32, nSymSize u32}` (C++ `AdsSymbolUploadInfo`) |
| `IGrpSymUpload` (0xF00B) | → blob |
| `IGrpDeviceData` (0xF100) | offset 0x0 → u16 adsState, 0x2 → u16 devState |
| other | `{Result: ErrInvalidGroup}` |

Write semantics (the table above is read-oriented): `IGrpSymValByHnd`
(offset = handle) writes new value bytes to the symbol, respecting READONLY
(error if read-only); `IGrpSymReleaseHnd` releases the handle. Name-based
writes (`IGrpSymValByName` 0xF004 via CMD_WRITE) are **rejected** with
`ErrInvalidGroup` (decision 2026-12-22): the TwinCAT 3 service spec lists
0xF004 as Reserved, the TX1000 table documents only READ_SYMVAL_BYNAME (a
read whose *write data* is the name), and every reference client writes
through the handle pair — AdsLib (SymbolAccess.cpp) and counsyl-pyads
(`write_by_name` = get_handle_by_name + write_by_handle). 0xF004 *is*
served under CMD_READ (name in the payload tail) and CMD_READ_WRITE (name
as write data — counsyl-pyads's read_by_name). Symbol names arrive
**without** a NUL terminator — the C++ client sends `symbolName.size()`
bytes of `c_str()` (AdsDevice.cpp:74-76), while counsyl-pyads sends them
*with* a trailing NUL (read_by_name appends `'\x00'`) — real clients
differ, so the server should tolerate an optional trailing NUL anyway.

Error mapping: unknown symbol → `ads.ErrSymbolNotFound` (0x0710) in `Result`;
read-only write → `ads.ErrAccessDenied` (0x0723) or `ErrInvalidAccess` (0x0704);
bad payload length → `ErrDeviceInvalidParam` (0x070B).

Response wire contract (verified against the C++ client's `ReceiveFrame`,
AmsConnection.cpp:303-352):
- Every response payload starts with the `Result` u32 (`AoEResponseHeader`);
  READ/READ_WRITE payloads continue with a u32 ReadLength
  (`AoEReadResponseHeader`), then data. The router forwards the handler's
  payload verbatim (dispatch.go `dispatchLocalInProcess`) — `HandleFrame`
  must include Result/ReadLength itself. READ/READ_WRITE **error** payloads
  are also 8 bytes `{Result, ReadLength=0}`: the client parses READ-family
  responses as `AoEReadResponseHeader` (8 bytes) and rejects shorter frames
  with `ADSERR_DEVICE_INVALIDSIZE` (AmsConnection.cpp:317-323).
- The client enforces payload sizes strictly: READ/READ_WRITE ≤ 8 + requested
  size (else `ADSERR_DEVICE_INVALIDSIZE` "frame too long"), READ_STATE exactly
  8 B, DEVICE_INFO ≤ 24 B, WRITE/WRITE_CONTROL ≤ 4 B. **The server must clamp
  symbol values to the requested read size** (the integration mock does the
  same with `data.resize(want)`).
- Status resolution is dual-channel: the client checks the response header's
  `ErrorCode` first (non-zero → status, payload skipped); otherwise it uses the
  payload's Result. Returning a Go error from `HandleFrame` makes the router
  set the header `ErrorCode` for you.

Note: `IGrpSymInfoByName` (0xF007) and `IGrpSymVersion` (0xF008) exist but are
unused by the C++ client — optional for v1.

Tests (table-driven, one per row above): each cmdId + each IGroup, success
and error paths; READWRITE atomicity (concurrent read+write sees consistent
state).

## S4. `deviceinfo.go` — device identity

```go
type Version struct { Version, Revision uint8; Build uint16 } // AdsVersion layout
func (s *Server) deviceInfoPayload() []byte
// { Result u32=0, Version(4B), Name[16]byte NUL-padded }
```
Name capped at 16 bytes (TwinCAT limit) — truncate or error on longer.

Tests: payload layout byte-exact; long name handling.

## S5. `register.go` — registration with the router (DECIDED: static port, no server config)

**Decision (2026-12-21): statically declared port.** The server's AMS port
is declared statically (e.g. a PLC-style server uses 851); it is never
allocated dynamically or inferred from traffic. This mirrors TwinCAT, where
server ports (851 PLC, 300 IO, 10000 SysServ, …) are fixed conventions.

**Amendment (2026-12-22): no config file.** `cmd/adsserver` is flag-only —
`-port` (default 26000) and `-name` — and always dials the router on
localhost (127.0.0.1:48898). The original S5 sketch had the server read a
small JSON config:
```json
{
  "AmsServer": {
    "Name": "MyServer",
    "Port": 851,
    "Router": { "Address": "127.0.0.1", "NetId": "192.168.1.20.1.1" }
  }
}
```
It was dropped: the port moves to the `-port` flag, and the router's NetId
needs no configuration at all — the router stamps its own NetId (loaded from
the *router's* config, `AmsRouter.NetId`) as `SourceNetId` on the
registration response, so `Register` learns it from
`respHdr.SourceNetId` (router/register.go `writeResponse`).

Registration flow on connect:
1. Server dials the router (127.0.0.1:48898 for `cmd/adsserver`).
2. Server sends a private `CmdRegisterPort` frame carrying
   `ads.RegisterPortRequest{Port}` (8 B: 6 B NetId — left zero, the router
   ignores it — + u16 port); the router binds that port to this conn under
   its own NetId and replies `ads.ResultResponse{result uint32}` (4 B,
   0 = ok).
3. On success the server's conn is the port's handler; the router dispatches
   inbound frames for that port here. The server flips its state
   CONFIG → RUN at this point (S1 decision).
4. On conn close the router releases the binding.

Connection lifecycle **DECIDED (2026-12-21)**: the server package exposes
only `Register` / `Serve` — the caller owns the connection lifecycle (no
built-in reconnect loop in v1). A standalone binary with reconnect/backoff
can wrap these later.

```go
// server stays independent of the router package: it only speaks the wire
// protocol and exposes a handler for inbound frames.
func (s *Server) Serve(conn net.Conn) error
func (s *Server) Register(conn net.Conn, port uint16) error
```

**Signature refinement (2026-12-22)**: the sketch above said
`Register(conn)`. The port must come from the static-port decision, but
`NewServer(name)` (S1, committed) takes only a name — so `Register` takes
the declared `port` explicitly and records it in `Server.port`. The first
refinement added a `routerNetId ads.NetId` parameter; the config-file
amendment the same day removed it again: the request's `NetId` field is
informational (the router ignores it and binds under its own NetId), and
`Server.netId` is set from `respHdr.SourceNetId` of the registration
response. Both fields were reserved "set at registration (S5)" in the S1
struct.

Register semantics (grounded in router/register.go + ads/control.go):
- Request: `CmdRegisterPort`, `StateFlagRequest`, non-zero invoke id
  (atomic counter; the header contract forbids 0), payload
  `RegisterPortRequest{Port: port}` (8 B, NetId zero).
  `EncodeFrame` does **not** rewrite `Header.Length` — set it to the
  payload length.
- Response: dual-channel status — the router stamps the result in the
  header `ErrorCode` *and* the payload `Result` (`writeResponse`); the
  header code wins, else the payload code (ads A3 dual-channel rule).
  Correlation: echoed `CmdId` + `InvokeId`, `StateFlagResponse`. The
  router's own NetId arrives as the response's `SourceNetId`.
- Success: `Server.port` recorded, `Server.netId` = response
  `SourceNetId`, state flips CONFIG → RUN (`markRegistered`). Failure:
  `*ads.Error{Code, Op: "register port"}` (e.g. `ErrPortAlreadyInUse`
  0x0506 on a taken or client-pool port — the router is the authority; no
  duplicated local validation). Port 0 is *not* an error at the router any
  more: it registers the conn as a client (router R6 amendment) — but
  `Register` is the server-port path, so callers always pass a real port.
- Serve: one `DecodeFrame` → `HandleFrame` → write loop, no goroutines
  (roadmap concurrency model). Response frames on the conn are ignored —
  the server sends no requests in v1 (notifications are phase 2).
  Returns the read error, including `io.EOF` when the peer closes.
- Ordering (found by the S5 tests, 2026-12-22): `Register` must complete
  *before* `Serve` starts on the same conn. Both read the conn, and a
  concurrent Serve would consume the router's registration response
  (Serve ignores response frames), leaving Register blocked until its
  deadline. Callers — `cmd/adsserver` (S6) and the integration harnesses —
  must follow this order; the C++ interop test and the router e2e test do.

`FrameHandler` is satisfied by `*Server.HandleFrame` (S3); the interface lives
in `router` (R2), and `server` imports it only if a compile-time check is
wanted — otherwise duck-typing via the conn is enough.

## S6. Sample symbols (for tests & demo)

`cmd/adsserver` registers a small set mirroring the C++ example project
(`PLC-TestProject` / `example.cpp` uses `MAIN.byByte[4]`):
v1 symbols are hardcoded defaults; flag- or file-declared symbol tables are
a later extension.
```
MAIN.byByte   BYTE
MAIN.byWord   WORD
MAIN.dwDWord  DWORD
MAIN.iInt     INT
MAIN.rReal    REAL
MAIN.bBool    BOOL
```
So the C++ `example.cpp` flow (read `MAIN.byByte[4]`, notification on index
0x4020) has a Go counterpart later.

`cmd/adsserver` runtime behaviour (implemented 2026-12-22):
- No config file (amendment 2026-12-22): flags only — `-port` (default
  26000, validated 1–65535) and `-name` (default "GoAdsServer"). The
  router is always 127.0.0.1:48898 (`ads.RouterPort`); the internal
  `serve(routerAddr, port, name, sigCh)` takes the router address as a
  parameter so tests can point it at an in-process router on a random port.
- Port guidance: user AMS ports belong in 25000–25999 (CUSTOMER) or
  26000–26999 (CUSTOMERPRIVATE); everything below 25000 is reserved for
  Beckhoff's own servers
  (https://infosys.beckhoff.com/content/1033/tc3_ads.net/9408352011.html).
  The binary *warns* (not fails) outside those ranges — the Go stack has no
  reserved ports, but a machine running both stacks would conflict. The
  default port is 26000.
- No-hang lifecycle: the dial is bounded (5 s) and the registration exchange
  deadline-bounded (10 s); serving itself has no deadline (a peer death
  surfaces as EOF/reset on the conn). SIGINT/SIGTERM close the conn → Serve
  returns → clean exit 0. Router gone → clean exit 0 with a note; any other
  Serve error → exit 1. No reconnect in v1 (S5 decision).
- Ordering: Register completes before Serve starts (S5 ordering rule).
- Tests: reserved-port warning, fast failure with the router down, full
  lifecycle through an in-process router (device-info round trip proves
  registration + serving; signal and router-close both end serve cleanly).

---

## Concurrency model
- One mutex (`SymbolTable.mu`) guards all symbol state; handlers lock per
  request. READWRITE holds the lock across both operations.
- No goroutines inside `server` — the router's per-conn reader calls
  `HandleFrame` synchronously (or via a per-conn queue if that proves
  limiting; v1: synchronous).

## Tests summary
1. `symboltable_test.go` — store semantics + blob round-trip.
2. `handler_test.go` — table-driven cmdId × IGroup matrix.
3. `deviceinfo_test.go` — layout.
4. Integration (milestone 2): client ↔ server over TCP through router.

## Deliverables & order
1. `symboltable.go` + tests
2. `handler.go` + tests (READ/WRITE first, then state/deviceinfo)
3. `server.go` + `deviceinfo.go`
4. `register.go` (after router R6 decision)
5. Sample symbols + `cmd/adsserver`.

Estimated size: ~600–800 lines including tests.