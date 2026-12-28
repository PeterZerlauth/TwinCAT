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

Server symbols use the integer/real/bool codes plus the variable-size
STRING / WSTRING / BIGTYPE codes. `ads.EncodeValue` / `ads.DecodeValue`
support SINT and LINT as of the 2026-12-21 fix; STRING / WSTRING ride the
NUL-terminated PLC buffer codecs (ads/plcstring.go, 2026-12-22) and BIGTYPE
the raw little-endian memory image (2026-12-22) — per the `SYMINFOSTRUCT`
doc, real TwinCAT reports *all* structs/arrays/user types as BIGTYPE (0x41)
and distinguishes them only via the type-name string.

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
| `CmdAddDevNote` (0x06) | register a device notification, return `{Result, hNotify}` (S8) |
| `CmdDelDevNote` (0x07) | cancel a notification by handle, return `{Result}` (S8) |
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
writes (`IGrpSymValByName` 0xF004 via CMD_WRITE) are **served** (decision
revised 2026-12-22, superseding an earlier same-day rejection): the write
data carries the NUL-terminated symbol name followed by the value bytes
(the first NUL ends the name — ADS names are NUL-free C strings, so the
value may contain any bytes); the server resolves the name and writes
through the table with the same rules as the handle path (exact size,
READONLY → ErrAccessDenied, ONCHA notifications). No reference client
defines this flow — AdsLib (SymbolAccess.cpp) and counsyl-pyads both
write through the handle pair, and the TwinCAT 3 service spec lists 0xF004
as Reserved — so this is a server-defined convention (roadmap.md user
suggestions item 6). 0xF004 is also served under CMD_READ (name in the
payload tail) and CMD_READ_WRITE (name as write data — counsyl-pyads's
read_by_name). Read-side symbol names arrive **without** a NUL terminator
— the C++ client sends `symbolName.size()` bytes of `c_str()`
(AdsDevice.cpp:74-76), while counsyl-pyads sends them *with* a trailing
NUL (read_by_name appends `'\x00'`) — real clients differ, so the server
tolerates an optional trailing NUL there anyway (the write-side NUL is
required: it is the name/value separator).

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

Note (2026-12-22, roadmap M5): `IGrpSymInfoByName` (0xF007) and
`IGrpSymVersion` (0xF008) are unused by the C++ client but served for full
symbol parity — 0xF007 answers `{DataType u32, Size u32}`, 0xF008 a single
`u32` (version 1). `IGrpSymDownload` (0xF00A) is served under CMD_WRITE:
a blob of `AdsSymbolEntry` structs (the 0xF00B upload encoding) registering
symbol definitions. See GO-PORT-ANALYSIS.md §15 for the detailed wire
formats and **S9** below for the server-side implementation.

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
struct. S7 (2026-12-22) reverted to `Register(conn)`: the port is a
`NewServer(name, port)` constructor argument, so Register reads it from
`Server.port` and rejects 0.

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
  router is always 127.0.0.1:48898 (`ads.DefaultRouterPort`); the internal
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

## S7. Simpler construction & start API (implemented 2026-12-22)

**Request (2026-12-22, user sketch):** simpler usage —
`server.NewServer(name, port)` + `err := server.Start()` instead of the
name-only constructor plus the caller-owned lifecycle `cmd/adsserver`
assembles today (bounded dial, register deadline, `go Serve`, signal
select, conn join). The server-side counterpart of router roadmap R8.

Current vs proposed:
```go
// current (caller owns the conn and the whole lifecycle; cmd/adsserver serve()):
s := server.NewServer(name)
conn, err := net.DialTimeout("tcp", routerAddr, dialTimeout)
conn.SetDeadline(time.Now().Add(registerTimeout))
s.Register(conn, port)
conn.SetDeadline(time.Time{})
go s.Serve(conn) // + signal select, close, join

// proposed (construct, then one call owning the lifecycle):
s := server.NewServer("TestAdsServer1", 851)
addSymbols(s.Table())
err := s.Start() // dial + register + serve; returns on failure or shutdown
if err == nil { ... }
```

Design (grounded in S5/S6; mirrors R8's shape):
1. **Constructor takes the AMS port**: `NewServer(name string, port uint16)
   *Server` (the user's sketch). Breaking for the 11 `NewServer(name)` call
   sites outside the definition (server tests, cmd/adsserver, integration
   test) — mechanical. The port then lives on the Server, so `Register`
   could drop its port argument (open question 3).
2. **`Start() error` owns the no-hang lifecycle** (S6): bounded dial (5 s)
   to the localhost router (127.0.0.1:48898 — the documented convention;
   the server never connects elsewhere), bounded registration exchange
   (10 s), then serving. The Register-before-Serve ordering rule (S5) is
   internalised. `Start` returns when the conn dies or `Stop()` closes it;
   the clean-exit mapping (EOF/ErrClosed → nil) stays in `cmd/adsserver`.
   The phase-2 cycle tickers (device notifications) stop when the serve
   phase ends — lifecycle ownership stays with `Start`.
3. **Router address**: the sketch shows `Start()` without arguments.
   Recommended split mirroring R8 (`NewRouter` / `NewRouterWithNetId`):
   `Start()` dials the default localhost router; `StartWithRouter(addr
   string) error` covers tests running an in-process router on a random
   port (today's `serve(routerAddr, ...)` parameter). Alternative: require
   the address as `Start(routerAddr string)` — simpler surface, every
   caller passes the default. Open question.
4. **`Stop()`** closes the router conn, unblocking the serve phase (the
   signal path in `cmd/adsserver` becomes `go s.Start()` + signal →
   `Stop()`). Mirrors R8's `Stop`.
5. **`Register`/`Serve` stay exported** as building blocks (tests drive
   them directly; the facade is additive).

Open questions — resolved 2026-12-22:
1. Argumentless `Start()` + `StartWithRouter` — taken (the recommended
   split, mirroring R8's `NewRouter`/`NewRouterWithNetId`).
2. `Start()` blocks until shutdown — taken (mirrors router `Run`; the
   clean-exit mapping stays in `cmd/adsserver`'s `serveDone`).
3. `Register(conn)` — taken: the port lives on the Server (constructor
   argument); Register rejects port 0 instead of sending a port-0 request
   (which at the router would mean "register a client", router R6).

Migration (done 2026-12-22): mechanical — `NewServer(name, port)` at all
call sites; `cmd/adsserver`'s `serve()` shrank to facade + signal wiring
(signature kept for main_test.go); the through-router tests drive
`StartWithRouter` / the exported `Register`+`Serve` building blocks.
New: `server/lifecycle.go` (Start/StartWithRouter/Stop, `startMu`-guarded
`stopped`/`routerConn` fields — Stop before or during the dial ends Start
with a `net.ErrClosed`-wrapping error, a stale Stop is consumed at Start
entry so restart works) and `server/lifecycle_test.go`.

---

## S8. Device notifications (phase 2 — implemented 2026-12-22)

`notification.go` implements the server side of device notifications: a
client registers interest in one symbol (CmdAddDevNote 0x06), the server
pushes its value (CmdDevNote 0x08) — periodically in SERVERCYCLE mode or on
every change in SERVERONCHA mode — and the client cancels (CmdDelDevNote
0x07). The vendored C++ reference is client-only, so the wire contract is
grounded in `third_party/ADS/AdsLib/standalone/` (`NotificationDispatcher.cpp`,
`AmsConnection.cpp`, `AmsRouter.cpp`, `AdsDef.h`, `AmsHeader.h`) and
cross-checked end-to-end by the C++ interop harness
(`integration/server/cxx/server_client.cpp`), which exercises both trans
modes through the Go router.

### Wire contract
- **ADD request**: 40-byte `AdsAddDeviceNotificationRequest`
  (AmsHeader.h:92-116 — six u32s + 16 reserved bytes). Short payload →
  `ErrDeviceInvalidParam` (0x070B).
- **ADD response**: exactly 8 bytes `{Result, hNotify}` with `hNotify != 0`.
  The client declares a 4-byte buffer and `ReceiveFrame` bounds the payload
  to `sizeof(AoEResponseHeader) + 4 = 8` (AmsConnection.cpp:317-332);
  `AmsRouter::AddNotification` reads the handle from the buffer only when
  Result is 0 (AmsRouter.cpp:262-264). Failures answer the 4-byte
  `{Result}` shape.
- **DEL request**: 4 bytes `{hNotify}`; response 4 bytes `{Result}`. Unknown
  handle → `ErrNotifyHandleInvalid` (0x0714). Ownership is not checked —
  handles are unique server-wide (one allocation counter), so a handle
  identifies its notification unambiguously no matter which client asks.
- **Push**: cmdId 0x08, `StateFlagRequest`, payload a single-stamp stream
  from `ads.EncodeDevNotePush` —
  `[L'][numStamps][stamp{ts u64, n u32}][sample{hNotify u32, size u32, data}...]`
  with `L' = len(payload) − 4`. The client prepends the AoE header length as
  a ring prefix and its dispatcher requires the first payload u32 to equal
  `prefix − 4` (NotificationDispatcher.cpp:56-105, AmsConnection.cpp:354-392).
  Push TargetNetId = the router's NetId (stays local), TargetPort = the ADD
  request's source-addr port (router-internal), Source = the server identity;
  the router restores the client's claimed port on the way back (router
  `deliverPush`, R9). Timestamps are FILETIMEs (100ns since 1601).

### Scope & validation
- **Handle-based only**: only `IGrpSymValByHnd` (0xF005) is served; other
  groups → `ErrInvalidGroup`. Name-based notification resolves to
  `(0xF005, symbolHandle)` client-side (AdsDevice.cpp), so this is a
  deliberate deviation from TwinCAT's `SRVNOTSUPP` — recorded here.
- **Trans modes**: SERVERCYCLE (3) and SERVERONCHA (4); anything else →
  `ErrTransModeNotSupported` (0x0713), checked before anything else.
  MaxDelay is a client-side hint and ignored; in ONCHA the request's union
  field is a change filter (AdsDef.h:386) — any change triggers, the filter
  is ignored.
- **cbLength**: the client's dispatcher aborts a push stream when a sample
  exceeds the declared cbLength (NotificationDispatcher.cpp:156-164), so a
  watch smaller than the symbol can never be served faithfully — ADD is
  rejected with `ErrInvalidWatchSize` (0x0717) when cbLength < symbol size,
  and the **full symbol value is always pushed**.
- **Push needs a conn**: ADD with no registered conn (the in-process router
  path, `handler != nil`) → `ErrNotifyClientUnknown` (0x0715).

### Change detection & tickers
- **ONCHA** pushes run on the writer's goroutine (the request path):
  `notifyChanged` fires after a write/readWrite that changed the symbol and
  pushes to every ONCHA notification watching that name whose last pushed
  value differs. The baseline is each notification's `lastValue` (the last
  pushed value), not the pre-write value; `SetWithOld`'s old copy is
  bookkeeping only.
- **SERVERCYCLE** uses one lazy ticker goroutine per notification (each
  carries its own cycleTime in 100ns units; cycleTime == 0 →
  `ErrDeviceInvalidParam`). This is the roadmap's **sole server-goroutine
  exception**, scoped to the cycle ticker. Tickers start inside the notifyMu
  critical section at ADD, so a concurrent DEL can never miss a ticker; the
  ticker is passed to the goroutine as an argument (`stop()` nils the field,
  so the goroutine never reads it — race-free).

### Concurrency & teardown
- All frames on the router conn — Serve's responses and every push —
  serialize through `connW` (a mutex-guarded writer), so frames never
  interleave. Lock order: `notifyMu` → `table.mu`; `connW.mu` is taken only
  after both are released (no lock held across network I/O).
- **Limitation (documented):** with multiple concurrent writers to the same
  symbol, push *ordering* is not guaranteed — each writer pushes its own
  value and they can interleave. Single-writer (the common case) is exact.
- `Serve` registers `connW` on start and calls `stopNotifications` on exit:
  tickers halted, registry cleared, `connW` detached — a later ADD then fails
  with 0x0715 instead of pushing into a dead conn.

Tests: `server/notification_test.go` — no-conn 0x0715; validation table
(0x070B / 0x0713 / ErrInvalidGroup / 0x0710 / 0x0717); 8-byte ADD response +
distinct handles + oversized cbSample accepted; DEL shapes (incl. 0x0714);
ONCHA push via write and READ_WRITE (no push when unchanged); cycle ticker
pushes + value change between ticks + DEL halts; Serve teardown empties the
registry. The C++ interop harness adds the end-to-end round-trips.

---

## Concurrency model
- One mutex (`SymbolTable.mu`) guards all symbol state; handlers lock per
  request. READWRITE holds the lock across both operations.
- No goroutines inside `server` on the request path — the router's per-conn
  reader calls `HandleFrame` synchronously. **Exception (S8):** each
  SERVERCYCLE notification owns one lazy ticker goroutine; ONCHA pushes and
  all frame writes run on the caller's goroutine / the `connW` serializer.

## Tests summary
1. `symboltable_test.go` — store semantics + blob round-trip.
2. `handler_test.go` — table-driven cmdId × IGroup matrix.
3. `deviceinfo_test.go` — layout.
4. `notification_test.go` — device notifications (S8): validation, ONCHA,
   cycle tickers, teardown.
5. Integration (milestone 2): client ↔ server over TCP through router —
   incl. the C++ AdsLib notification round-trips (S8).

## Deliverables & order
1. `symboltable.go` + tests — **done**
2. `handler.go` + tests (READ/WRITE first, then state/deviceinfo) — **done**
3. `server.go` + `deviceinfo.go` — **done**
4. `register.go` (after router R6 decision) — **done**
5. Sample symbols + `cmd/adsserver` — **done**
6. `notification.go` + `payload.go` extensions (Phase 2: ADD/DEL/Push,
   tickers, router push-path) — **done** (S8)
7. `lifecycle.go` — `Start`/`StartWithRouter`/`Stop` facade (S7) — **done**
8. S9: symbol parity groups 0xF007 / 0xF008 / 0xF00A — **done** (root
   roadmap Milestone 5)
9. S10: handler override hooks (`OnRead`/`OnWrite`/`OnReadWrite`) —
   **done** (2026-12-22, user suggestion)
10. Phase 3: symbol attributes & RPC — **deferred** (root roadmap Phase 3)

## S9. Symbol Parity Completion (Milestone 5)

To reach full functional parity with the range 0xF003–0xF00C specified in the
standing directive, the following index groups must be handled by the server
(wire formats: GO-PORT-ANALYSIS.md §15):

- [x] `IGrpSymInfoByName` (0xF007): Return basic symbol information (name, type,
  size) by name. (Investigation: `SymbolInfoByName` is the non-extended version
  of 0xF009).
- [x] `IGrpSymVersion` (0xF008): Return the version/revision of a symbol.
- [x] `IGrpSymDownload` (0xF00A): Handle symbol table download requests. In an
  in-memory server, this might be a no-op or an error (ERR_NOT_SUPPORTED)
  unless a mechanism to "load" symbols is added.

Tests: Table-driven tests in `handler_test.go` covering each group's request/response.

**Status: DONE — all three handled in `server/handler.go` (0xF007/0xF008/0xF00A)
with table-driven tests; checkboxes updated 2026-12-26.**

---

## S10. Handler override hooks (2026-12-22 — implemented)

User-requested extension point: applications should be able to replace the
server's default index-group handling. `Server` carries three exported hook
fields, named after the user's sketch, with the user's final signatures:

```go
OnRead      func(indexGroup, indexOffset uint, length int) (data []byte, err error)
OnWrite     func(indexGroup, indexOffset uint, data []byte) error
OnReadWrite func(indexGroup, indexOffset uint, readSize int, writeData []byte) (data []byte, err error)
```

- **Full override**: a non-nil hook fully serves the matching command —
  `OnRead` all of CmdRead, `OnWrite` all of CmdWrite, `OnReadWrite` all of
  CmdReadWrite (server/handler.go consults the hook before dispatching).
  The built-in index-group switch runs only while the hook is nil; there
  is no fall-through flag.
- **Error convention**: a hook error means success when nil or
  `ads.NoError` (code 0x0000); any other error's ADS code is written back
  to the client (use the `ads` sentinels, e.g. `ads.ErrSymbolNotFound`, or
  any `*ads.Error`). Read data is clamped to the requested size via
  `clampRead`, exactly like every built-in path. The `ads` error catalog
  was completed to the full Beckhoff "ADS Return Codes" table for this
  (global 0x0–0x1E, router 0x500–0x50D, device 0x724–0x739, client 0x756,
  RTime 0x1000–0x101A; names via a `codeName` switch).
- **Escape hatch**: a hook that wants to keep built-in behaviour for some
  index groups serves them itself through `s.Table()` — handle-based
  groups work (`Table().GetByHandle(uint32(indexOffset))`).
- **Known limitation**: the hooks do not see the bytes following the
  request header, so a hooked server cannot serve the name-based index
  groups (they carry the symbol name in the tail — e.g. IGrpSymValByName
  0xF004, and the 0xF003 name→handle lookup the client's `Read`/`Write` /
  `CreateVariableHandle` go through). Custom groups and handle-based groups work.
- **Contract** (documented on the fields): set the hooks before
  `Start`/`Serve`, like the symbol table; hooks run without holding any
  server lock, so changing a hook while serving is a data race; `s.Table()`
  access from a hook is safe; never call `HandleFrame`/`Start`/`Stop` from
  a hook.

Tests: `server/hooks_test.go` (override with argument assertions, clamp,
`ads.NoError` success, table escape hatch, error propagation,
write/readWrite hooks, custom group 0xFFFF, nil-hook built-in paths) and
e2e `TestClientHandlerHooks` (integration/client — hook-served custom
group via `Read`/`Write`, handle-based symbol read/write through the
table escape hatch).

---

## Phase 3. Symbol Attributes & RPC Support (Advanced)

Deferred advanced feature (root roadmap Phase 3). Implements the ability to
mark symbols with attributes (e.g. `TcRpcEnable`) and invoke RPC methods on
the server. Full investigation: GO-PORT-ANALYSIS.md §16.

Key findings so far:
- **Discovery**: RPC-enabled symbols are flagged via
  `ADSSYMBOLFLAG_TCCOMIFACEPTR` (bit 4) in `AdsSymbolEntry.flags`; type
  definitions uploaded via 0xF012 can carry attributes describing RPC
  capabilities.
- **Invocation**: not a plain memory read/write — a method call on a PLC
  object, targeting a symbol path + method name with serialized parameters
  and a return value; exact wire format (dedicated cmdId vs. index group)
  still to be verified against a real target.

Implementation outline:
1. **Attribute Storage**: Extend `Symbol` struct to store a list of attributes
   (name, value) or a bitmask.
2. **Wire Format**: Ensure `UploadBlob` carries the `TCCOMIFACEPTR` flag /
   attribute metadata so clients can discover RPC-capable symbols.
3. **RPC Execution**: Add a handler path for RPC method calls: find object →
   verify RPC flag → look up method → execute → return result.
4. **Parameter Mapping**: Implement encoding/decoding of method parameters
   (input, output, and return values) based on the symbol's type information.

Tests: `server/rpc_test.go` — mock RPC method, call via client, verify return
value and output parameters.

The following items were identified during review:

- [x] **S-H1: CycleTime Floor** (Priority: Medium)
  - `cycleTime=1` (100ns) can cause CPU exhaustion and wire flooding.
  - Implemented: `minCycleTime` = 10000 (1ms) in 100ns units; cycle-mode ADDs
    below the floor are rejected with `ErrDeviceInvalidParam` in
    `handleAddDevNote`. Test: `TestAddDevNoteValidation/cycle_below_1ms_floor`.

- [x] **S-H2: Serve Concurrency Guard** (Priority: Low)
  - `Server` assumes a single `Serve` call; concurrent calls corrupt `connW` and teardown state.
  - Implemented: `Serve` rejects a second concurrent call (connW doubles as the
    serving flag); after the first Serve exits the Server can be served again.
    Test: `TestServeConcurrentGuard`.

- [x] **S-H3: Strict Push Parsing** (Priority: Minor)
  - `ParseDevNotePush` ignores trailing bytes if `numStamps` is small.
  - Implemented: trailing-byte check added; a `numStamps` that is too small to
    consume the payload is now an error. Test:
    `TestParseDevNotePushErrors` (trailing-bytes case).

- [x] **S-H4: SymbolTable.Set Consolidation** (Priority: Minor)
  - `Set` is now test-only; refactor it to delegate to `SetWithOld` to unify rules.
  - Implemented: `Set` is a thin wrapper over `SetWithOld` (discards the old
    value), so the READONLY/size/not-found rules live in one place.

- [ ] **Deferred: shared named layouts / type registry** (P3 of the
  2026-12-28 type-system work). Reflect symbols currently derive their
  layout per registration; a registry of named PLC layouts (shared by
  struct/array/reflect symbols, uploadable via the symbol-info groups)
  remains open. Also deferred: `ads:"size=N"` tag sugar.
