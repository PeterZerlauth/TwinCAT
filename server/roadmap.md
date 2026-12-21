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
func (s *Server) Register(router Router) error  // see S5 — register port with router
func (s *Server) State() State
```

`State`:
```go
type State struct { AdsState, DevState uint16 }
// ADSSTATE values (AdsDef.h): CONFIG=1, PREOP=2, BOOT=3, SAFEOP=4, OP=8, ERROR=0x10...
// DEVSTATE: INVALID=0, RESET=1, BOOT=2, INIT=3, PREOP=4, SAFEOP=8, OP=0x10...
```
State machine: minimal — accept SetState values, echo them on ReadState.
Full TwinCAT state machine (with transitions/errors) is out of scope.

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
    Flags    uint32   // ADS symbol flags (bit0 writable, ...)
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
truth in `ads/symbol.go`): per symbol, 24B header + NUL-terminated
name/type/comment strings; `entryLength` = total entry size; `iGroup` =
`IGrpSymValByHnd` (0xF005), `iOffs` = handle.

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
| `CmdRead` (0x02) | parse `ReadRequest`; switch on IGroup (below); return `{Result, data}` |
| `CmdWrite` (0x03) | parse `WriteRequest`; switch on IGroup; return `{Result}` |
| `CmdReadWrite` (0x09) | parse `ReadWriteRequest`; do read+write atomically (one lock); return `{Result, ReadSize, data}` |
| `CmdReadState` (0x04) | return `{Result, AdsState, DevState}` |
| `CmdWriteControl` (0x05) | parse `WriteControlRequest`; set state; return `{Result}` |
| `CmdReadDeviceInfo` (0x01) | return `{Result, version, name}` (S4) |
| `CmdAddDevNote` (0x06) | phase 2: allocate handle, return it |
| `CmdDelDevNote` (0x07) | phase 2 |
| unknown | `{Result: ErrUnsupportedCmd}` |

Index-group dispatch for READ/WRITE:
| IGroup | behaviour |
|--------|-----------|
| `IGrpSymHndByName` (0xF003) | payload = name → `{Result: 0, data: u32 handle}` |
| `IGrpSymValByName` (0xF004) | payload = name → value bytes |
| `IGrpSymValByHnd` (0xF005) | offset = handle → value bytes |
| `IGrpSymReleaseHnd` (0xF006) | offset = handle → ok |
| `IGrpSymInfoByNameEx` (0xF009) | payload = name → symbol entry blob |
| `IGrpSymUploadInfo` (0xF00C) | → `{count, size}` |
| `IGrpSymUpload` (0xF00B) | → blob |
| `IGrpDeviceData` (0xF100) | offset 0x0 → u16 adsState, 0x2 → u16 devState |
| other | `{Result: ErrNoIndexMap}` |

Error mapping: unknown symbol → `ads.ErrSymbolNotFound` code in `Result`;
read-only write → appropriate ADS device error; bad payload length →
`ErrInvalidParam`.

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

## S5. `register.go` — registration with the router (DECIDED: config-driven)

**Decision (2026-12-21): config-driven.** The server's AMS port is declared
statically in the server's config (e.g. a PLC-style server uses 851); it is
never allocated dynamically or inferred from traffic. This mirrors TwinCAT,
where server ports (851 PLC, 300 IO, 10000 SysServ, …) are fixed conventions.

Server config (small JSON, `cmd/adsserver --config <file>`):
```json
{
  "AmsServer": {
    "Name": "MyServer",
    "Port": 851,
    "Router": { "Address": "127.0.0.1", "NetId": "192.168.1.20.1.1" }
  }
}
```

Registration flow on connect:
1. Server dials `Router.Address:48898`.
2. Server sends a private `CmdRegisterPort` frame carrying its config
   `{port}`; the router binds that port to this conn under its own NetId and
   replies `{result uint32}` (0 = ok).
3. On success the server's conn is the port's handler; the router dispatches
   inbound frames for that port here.
4. On conn close the router releases the binding.

```go
// server stays independent of the router package: it only speaks the wire
// protocol and exposes a handler for inbound frames.
func (s *Server) Serve(conn net.Conn) error   // read frames → HandleFrame → reply
func (s *Server) Register(conn net.Conn) error // send CmdRegisterPort, check result
```
`FrameHandler` is satisfied by `*Server.HandleFrame` (S3); the interface lives
in `router` (R2), and `server` imports it only if a compile-time check is
wanted — otherwise duck-typing via the conn is enough.

## S6. Sample symbols (for tests & demo)

`cmd/adsserver` registers a small set mirroring the C++ example project
(`PLC-TestProject` / `example.cpp` uses `MAIN.byByte[4]`):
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