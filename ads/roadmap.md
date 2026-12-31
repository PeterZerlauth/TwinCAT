# `ads/` — shared protocol package (detailed roadmap)

The single source of truth for AMS/ADS framing, constants and codec.
**Stdlib only.** Imported by `client/`, `router/`, `server/`.

> **Split (2026-12-30):** the symbol/value/data-type domain (`symbol.go`,
> `symbol_value.go`, `datatype.go`, `struct.go`, `reflect.go`, `arr.go`,
> `plcstring.go`, `rpc.go`, `rpcinfo.go`, the type codes, `SymFlag*`) moved to
> a new top-level `symbol/` package; `ads/` keeps the pure wire protocol.
> Sections below describing those files now refer to `symbol/`.

Design rules (from the project ground rules):
- Flat: one type / one concern per file, no deep nesting, no closures.
- Pure functions where possible (encode/decode, parse/format) → trivially unit-testable.
- Little-endian everywhere on the wire (`encoding/binary.LittleEndian`).
- Errors: `ads.Error` wrapping an ADS return code + Go sentinel errors.

---

## A1. `netid.go` — AMS NetId

C++ source: `AdsLib/standalone/AmsNetId.cpp`, `AdsLib/AdsDef.cpp`.

Exact C++ behaviour to replicate:
- `AmsNetId` is 6 bytes, printed `b0.b1.b2.b3.b4.b5` (decimal, each byte).
- Constructor from `uint32` IPv4: bytes 0–3 = IPv4 (network order),
  `b4=1`, `b5=1` (TwinCAT convention).
- Constructor from string: split on `.`, up to 6 segments, `atoi % 256`;
  **wrong segment count or extra segments → zero NetId** (not an error).
- `operator bool` → false only for the all-zero NetId.
- `makeAbsolute(netId, systemNetId)`: if first 4 bytes are zero but b4/b5 set,
  copy systemNetId's first 4 bytes in (used for relative NetIds).
- Ordering: lexicographic byte compare (`operator<`).

**Decision (2026-12-21): strict parse — return an error.** The C++ library
silently resets a malformed NetId string to all-zero, which hides bugs. Since
we control both ends (our client/router/server all parse NetIds), the Go port
returns a descriptive error instead. This is a deliberate, documented
deviation from C++ behaviour.

Go API:
```go
type NetId [6]byte

func ParseNetId(s string) (NetId, error) // STRICT: error on wrong segment count,
                                         // non-numeric/empty segments, or >255
func (n NetId) String() string           // "192.168.0.2.1.1"
func NetIdFromIPv4(u32 uint32) NetId     // b4=b5=1
func (n NetId) IsZero() bool
func (n NetId) MakeAbsolute(system NetId) NetId // returns copy with system's b0..b3
```
Parsing rules (strict): split on `.`, require **exactly 6** non-empty numeric
segments, each in 0..255 (no `% 256` wrap, no negative, no sign); otherwise
return `ErrInvalidNetId`. Empty string → error.
Tests (`netid_test.go`): round-trip parse/format; `"192.168.0.2.1.1"` ok;
short input (5 or 7 segments) → error; empty segment → error; value 256 →
error; non-numeric → error; IPv4 constructor; MakeAbsolute cases.

## A2. `addr.go` — AMS address + port constants

C++ source: `standalone/AdsDef.h` (struct + constants), `AdsDef.cpp`.

```go
type Address struct { NetId NetId; Port uint16 }

const (
    PortBase    = 30000 // first local AMS port
    NumPortsMax = 128   // ports 30000..30127
    DefaultRouterPort  = 48898 // 0xBF02, AMS/TCP router
    SecurePort  = 8016  // TLS router (phase 2)
)
// well-known server ports (subset used by the lib):
const (
    PortPLC    = 801
    PortPLCTC3 = 851
    PortIO     = 300
    PortNC     = 500
    // ... full set from AdsDef.h as needed
)
```
Tests: trivial (constants + `Address` equality via `==`).

## A3. `cmd.go` — command ids, index groups, flags

C++ source: `standalone/AdsDef.h`.

```go
// cmdId (standard ADS/TwinCAT services, ADSSRVID_* 0x01..0x09)
const (
    CmdReadDeviceInfo uint16 = 0x01
    CmdRead           uint16 = 0x02
    CmdWrite          uint16 = 0x03
    CmdReadState      uint16 = 0x04
    CmdWriteControl   uint16 = 0x05
    CmdAddDevNote     uint16 = 0x06
    CmdDelDevNote     uint16 = 0x07
    CmdDevNote        uint16 = 0x08
    CmdReadWrite      uint16 = 0x09
)
// Private control-plane cmdIds — NOT part of the standard ADS protocol; used
// only between our client/server and our private router. High range so they
// can never collide with the small standard cmdId space.
const (
    CmdOpenPort     uint16 = 0x8001 // client → router: allocate a client port (30000..30127)
    CmdClosePort    uint16 = 0x8002 // client → router: release a client port
    CmdRegisterPort uint16 = 0x8003 // server → router: bind a config-declared AMS port
)
// stateFlags
const (
    StateFlagRequest  uint16 = 0x0004
    StateFlagResponse uint16 = 0x0005
)
// index groups (subset in scope first)
const (
    IGrpSumupRead    uint32 = 0xF080 // SUMUP batch access (planned — master roadmap)
    IGrpSymTab       uint32 = 0xF000
    IGrpSymName      uint32 = 0xF001
    IGrpSymVal       uint32 = 0xF002
    IGrpSymHndByName uint32 = 0xF003
    IGrpSymValByName uint32 = 0xF004
    IGrpSymValByHnd  uint32 = 0xF005
    IGrpSymReleaseHnd uint32 = 0xF006
    IGrpSymInfoByName uint32 = 0xF007
    IGrpSymInfoByNameEx uint32 = 0xF009
    IGrpSymUpload    uint32 = 0xF00B
    IGrpSymUploadInfo uint32 = 0xF00C
    IGrpDeviceData   uint32 = 0xF100
)
// ADSTRANSMODE
const (
    TransModeCyclic   uint32 = 0x01 // phase 2 (notifications)
    TransModeOnChange uint32 = 0x02 // phase 2
)
// device data offsets
const (
    DevDataAdsState uint32 = 0x0
    DevDataDevState uint32 = 0x2
)
```
Tests: none needed (constants), but a compile-time sanity test that values
match `AdsDef.h` is cheap and protects against typos.

## A4. `errors.go` — error codes

C++ source: `standalone/AdsDef.h` (`ADSERR_*`, `GLOBALERR_*`, `ROUTERERR_*`),
`AdsException.h`. Values verified against the header:

```go
type Error struct {
    Code uint32 // ADS return code (errorCode field of AoEHeader)
    Op   string // which operation failed, for context
}
func (e *Error) Error() string   // "ads: read: symbol not found (0x0710)"
func (e *Error) Is(target error) bool // match by sentinel

// Global codes (ERR_GLOBAL = 0x0000)
var (
    ErrTargetPortNotFound = &Error{Code: 0x0006} // ADS server not started
    ErrMissingRoute       = &Error{Code: 0x0007} // no route to target machine
    ErrNoMemoryGlobal     = &Error{Code: 0x0019}
    ErrTcpSend            = &Error{Code: 0x001A}
)

// Router codes (ERR_ROUTER = 0x0500)
var (
    ErrPortAlreadyInUse = &Error{Code: 0x0506}
    ErrPortNotRegistered = &Error{Code: 0x0507}
    ErrNoMoreQueues     = &Error{Code: 0x0508}
)

// Device/ADS codes (ERR_ADSERRS = 0x0700)
var (
    ErrServiceNotSupported = &Error{Code: 0x0701}
    ErrInvalidGroup        = &Error{Code: 0x0702}
    ErrInvalidOffset       = &Error{Code: 0x0703}
    ErrInvalidAccess       = &Error{Code: 0x0704} // read/write not permitted
    ErrInvalidSize         = &Error{Code: 0x0705}
    ErrInvalidData         = &Error{Code: 0x0706}
    ErrDeviceBusy          = &Error{Code: 0x0708}
    ErrDeviceNoMemory      = &Error{Code: 0x070A}
    ErrDeviceInvalidParam  = &Error{Code: 0x070B}
    ErrDeviceNotFound      = &Error{Code: 0x070C}
    ErrDeviceExists        = &Error{Code: 0x070F}
    ErrSymbolNotFound      = &Error{Code: 0x0710}
    ErrSymbolVersionInvalid = &Error{Code: 0x0711}
    ErrDeviceInvalidState  = &Error{Code: 0x0712}
    ErrTransModeNotSupported = &Error{Code: 0x0713}
    ErrNotifyHandleInvalid = &Error{Code: 0x0714}
    ErrDeviceTimeout       = &Error{Code: 0x0719}
    ErrAccessDenied        = &Error{Code: 0x0723}
)

// Client codes (0x0740+)
var (
    ErrClientError      = &Error{Code: 0x0740}
    ErrClientInvalidParam = &Error{Code: 0x0741}
    ErrDupInvokeId      = &Error{Code: 0x0744}
    ErrSyncTimeout      = &Error{Code: 0x0745}
    ErrPortNotOpen      = &Error{Code: 0x0748}
    ErrNoAmsAddress        = &Error{Code: 0x0749}
    ErrSyncInternal     = &Error{Code: 0x0750}
    ErrRemoveHash       = &Error{Code: 0x0752}
    ErrSyncPortLocked   = &Error{Code: 0x0755}
)
```
Tests: `errors.Is` matching, message formatting, code→name table completeness.

## A5. `header.go` — wire headers

C++ source: `AmsHeader.h`.

```go
// AoEHeader — 32 bytes, all integers little-endian
type Header struct {
    TargetNetId NetId  // 6B
    TargetPort  uint16 // 2B
    SourceNetId NetId  // 6B
    SourcePort  uint16 // 2B
    CmdId       uint16 // 2B
    StateFlags  uint16 // 2B  (0x0004 request / 0x0005 response)
    Length      uint32 // 4B  payload length ONLY
    ErrorCode   uint32 // 4B  0 in requests
    InvokeId    uint32 // 4B  correlation id (never 0)
}

func (h Header) Encode() []byte             // 32 bytes
func DecodeHeader(b []byte) (Header, error) // b must be >= 32

// AmsTcpHeader — 6 bytes: u16 reserved (=0) + u32 LE length (= 32 + payloadLen)
type TcpHeader struct { Reserved uint16; Length uint32 }
func EncodeTcpHeader(payloadLen int) []byte
func DecodeTcpHeader(b []byte) (TcpHeader, error)
```
Tests: golden byte vectors (hand-computed), encode/decode round-trip,
truncated input → error, reserved field ignored on decode.

## A6. `frame.go` — frame build/parse

C++ source: `standalone/AmsSocket.cpp` (Write/ReadHeader), `Frame.h/.cpp`
(replaced by `[]byte`), `standalone/AdsLib.cpp` (request payload builders).

Wire layout: `[TcpHeader 6B][AoEHeader 32B][payload]`.
- `TcpHeader.Length = 32 + len(payload)`.
- `AoEHeader.Length = len(payload)`.
- Reader side mirrors `AmsSocket::ReadHeader`: read 6B, if <32 skip and retry;
  read 32B; if `AoEHeader.Length != TcpHeader.Length-32` skip the whole frame
  and retry (defensive, matches C++ behaviour).

```go
func EncodeFrame(h Header, payload []byte) []byte
func DecodeFrame(r io.Reader) (Header, []byte, error) // reads exactly one frame

// request payload structs + builders (payload AFTER the 32B header):
type ReadRequest struct { IGroup, IOffset, Size uint32 }        // 12B
type WriteRequest struct { IGroup, IOffset, Size uint32; Data []byte }
type ReadWriteRequest struct { IGroup, IOffset, ReadSize, WriteSize uint32; WriteData []byte }
type ReadStateRequest struct{}                                   // empty
type WriteControlRequest struct { AdsState, DevState uint16; Data []byte }
type ReadDeviceInfoRequest struct{}                              // empty
type AddDevNoteRequest struct { IGroup, IOffset, CbSample, TransMode, MaxDelay, CycleTime uint32; Reserved [16]byte }
type DelDevNoteRequest struct { Handle uint32 }

// response payload parsers:
type ReadResponse struct { Result uint32; Data []byte }
type WriteResponse struct { Result uint32 }
type ReadWriteResponse struct { Result uint32; ReadSize uint32; Data []byte }
type StateResponse struct { Result uint32; AdsState, DevState uint16 }
type DevNotePush struct { TimeStamp uint64; Handle uint32; SampleSize uint32; Sample []byte }
```
Tests: encode→decode round-trip for every request type; frame with mismatched
AoE length is skipped (two frames concatenated → second parsed); payload
length boundary cases (0, 1, max).

## A7. `symbol.go` — symbol entries + type codes

C++ source: `SymbolAccess.h/.cpp` (`AdsSymbolEntry`, `SymbolEntry::Parse`).

Entry layout (30B header + NUL-terminated strings; verified against
`AdsDef.h` — the three string lengths are `uint16_t` and do NOT count the
NUL, the wire bytes do):
```
u32 entryLength  u32 iGroup  u32 iOffs  u32 size  u32 dataType
u32 flags        u16 nameLength  u16 typeLength  u16 commentLength
name (nameLength bytes + NUL)  type (typeLength bytes + NUL)  comment (commentLength bytes + NUL)
```
```go
type SymbolEntry struct {
    EntryLength, IGroup, IOffset, Size, DataType, Flags uint32
    Name, Type, Comment string // strings without NUL
}
func ParseSymbolEntries(blob []byte) ([]SymbolEntry, error) // walk entryLength chain

// dataType codes (verify full list against SymbolAccess.cpp / TwinCAT docs)
const (
    DTBool uint32 = 0x01; DTInt uint32 = 0x02; DTDInt uint32 = 0x03
    DTReal uint32 = 0x04; DTLReal uint32 = 0x05; DTByte uint32 = 0x11
    DTWord uint32 = 0x12; DTDWord uint32 = 0x13; DTLWord uint32 = 0x15
)
// value helpers used by client typed read/write
func EncodeValue(dataType uint32, v any) ([]byte, error)
func DecodeValue(dataType uint32, b []byte) (any, error)
```
Tests: parse hand-built blob (single + multiple entries); truncated blob →
error; name/type/comment with embedded NULs; EncodeValue/DecodeValue round-trips
for each supported type.

---

## Deliverables & order (within `ads/`)
1. `netid.go` + `addr.go` + `cmd.go` + `errors.go` (constants & types first)
2. `header.go` + tests
3. `frame.go` + `payload.go` + tests
4. `symbol.go` + `nulstring.go` + tests
5. `go vet` + `go test ./ads/` green.

Estimated size: ~700–900 lines including tests. No external imports beyond
`bytes`, `encoding/binary`, `errors`, `fmt`, `io`, `math`, `strconv`,
`strings`.

---

## Known Issues & Improvements (Review 2026-12-21)
- [x] **Critical**: Add `MaxFrameSize` check in `DecodeFrame` to prevent OOM from malformed/malicious length headers.
      **Resolved**: `MaxFrameSize = 4 MiB` (`frame.go`). A frame whose TCP
      framing length exceeds `HeaderSize+MaxFrameSize` is rejected with
      `ErrFrameTooLarge` *before* any allocation or skip — skipping a
      multi-gigabyte "frame" on a live stream would stall the connection,
      and allocating it could OOM. The check also removes a latent 32-bit
      overflow in the `int(tcpLen)` conversion. Tests: oversize rejection +
      exact-boundary acceptance.
- [x] **Improvement**: Extract NUL-termination trimming to a helper function for consistency across `payload.go` and `symbol.go`.
      **Resolved**: new `nulstring.go` owns both NUL-string flavours: `nulTrimmed`
      (scan to first NUL — NUL-padded fixed fields, e.g. the device name in
      `ParseDeviceInfoResponse`) and `parseNulString` (declared length +
      consumed NUL — symbol entry name/type/comment). Symbol strings keep
      embedded NULs inside the declared length, matching the C++ reference
      (`SymbolEntry::Parse` builds `std::string(ptr, length)`).
- [x] **Ergonomics**: Consider relaxing type constraints in `EncodeValue`/`DecodeValue` to support standard Go `int` via internal casting.
      **Resolved**: `EncodeValue` now accepts a plain Go `int` for every
      integer ADS type, range-checked against the wire width (out-of-range
      values error instead of silently truncating). `DecodeValue` deliberately
      keeps returning the native wire types (`int16`, `int32`, `uint8`, …)
      so encode→decode round trips stay type-stable.
- [x] **CI**: `nul.go` broke the Windows checkout — `nul` is a reserved
      device name on Windows, so git refuses the path `ads/nul.go`
      ("invalid path", exit 128) and the windows-latest CI job died before
      any test ran. **Resolved 2026-12-22**: renamed to `nulstring.go`
      (+ `nulstring_test.go`); no code change, the file name was the whole
      problem. A repo-wide scan found no other reserved-name files.
- [x] **Gap**: the symbol entry parser jumped straight to `EntryLength`,
      silently dropping the flag-gated trailing sections real PLCs emit.
      **Resolved 2026-12-28**: `parseSymbolEntry` now walks the sections
      in C# order — type GUID (0x8, skipped), attributes (0x1000, parsed
      into the new `SymbolEntry.Attributes []DataTypeAttribute`),
      extended flags (0x8000, skipped); trailing refactor chain/padding
      tolerated. The encoder writes the attribute section and sets
      `SymFlagAttributes` automatically. Implemented in `symbol/`
      (`parseSymbolEntry`, `SymbolEntry.Attributes`); the server attaches
      attributes via `SymbolTable.SetAttributes`.

## B1. Protocol Logging with slog

The `ads/` stack uses a protocol logger (`logging.Logger`) gated by Go's
`slog` levels. This replaces the former `Logging(true/false)` toggle pattern.

- `logging.New()` writes to stderr at the default `slog.LevelError` —
  only app-stopping failures show; the zero value is silent. `Logf`
  prints protocol traces at Debug, so they need an explicit lower level.
- `SetLevel(slog.LevelDebug)` turns protocol logging on — per-frame
  request/response details, connection lifecycle, device data pushes (the
  former `Logging(true)` mode). `slog.LevelError`, or any level ≥ Info,
  silences it again (the former `Logging(false)` mode).
- `Logger.Logf` is the single output channel, so levels ≥ Info carry no
  separate message class yet; per-level filtering can be added later
  without an API change.
- Each of `client.Client`, `router.Router`, and `server.Server` exposes a
  `Logging(level slog.Level)` method delegating to `SetLevel`;
  `cmd/ads-router -log <level>` passes a slog.Level int through
  (`-log -4` for debug frames; it applies only when passed explicitly).
- Tests use the same levels: `slog.LevelDebug` to verify verbose output,
  `slog.LevelError` to verify silence when logging is suppressed.

---

## Real-PLC verification & gap closure (2026-12-31)

Full chain verified end-to-end with adstool (all 16 commands) and the Go
client: **client → local Go router (127.0.0.1:48898) → remote Beckhoff
router (192.168.0.8:48898, NetId 192.168.56.1.1.1, host "dell") →
TwinCAT runtime 192.168.56.1.1.1:851** ("Plc30 App v3.1 build 2144",
29 symbols, 65 data types). The remote router's NetId was discovered via
AMS SERVERINFO (service 1) over UDP and corrected in `config.json`
(commit f70e27c — it is *not* 192.168.0.8.1.1).

### Verified — no action needed
- ADDROUTE on the remote router: correct credentials → RESULT 0; wrong
  password → 1796 (0x0704 ErrInvalidAccess) — detection works.
- Remote read/write through the chain: `state` → 5 (RUN); symbol read +
  write on MAIN.byByte (0 → 42 → verified → restored 0); `plc
  show-symbols` (7.5 KB JSON); `raw` read of 0x4040 (PLC image group).
- TwinCAT system services on the real machine: `license` (onlineinfo:
  TC3 ADS / TC3 PLC / TC3 IO all "Valid (Trial)"; platformid 92;
  systemid 30FCDF01-…; volumeno), `rtime read-latency` (15 Windows +
  1 RT core, 2611 MHz), `pciscan` (0 devices), `ecat list-masters` /
  `list-slaves` (empty — no EtherCAT), `dc-diag print` (0x6
  ErrTargetPortNotFound — no DC-capable EtherCAT service).
- Local Go stack: all 16 adstool commands pass against the Go router +
  sample server (state/--compare/RECONFIG, var, plc, raw 0xF00B/0xF004,
  all 6 file ops, startprocess, sysserv reconfig, netid, addroute; clean
  0x702 negatives for registry/ecat/dc-diag/license/pciscan/rtime).
- The `realtc` suite (internal/integration/realtc/, `-tags realtc`,
  gated on REALTC_NETID) already covers the client API surface: typed +
  atomic read/write, handles, structs/arrays/PLC strings, RPC,
  notifications (cycle + on-change), file service + find, SetNumProc /
  StartProcess, symbol + data-type upload, ReadDeviceInfo/ReadState.

### Gap closure (2026-12-31)

All five gaps from the verification run are closed. Items 4 and 5 are
standing notes and policy, not defects.

1. **Router: fast-fail pending dials — fixed.** `router/route.go` now
   splits the deadline: a new `dialConnectTimeout` (4 s, under the
   client's 5 s `ads.DefaultTimeout`) bounds the TCP/TLS connect phase,
   while `dialTimeout` (10 s) only bounds the TLS connect-info exchange.
   `ensureConn` waiters inherit the in-flight dial's outcome
   (`route.dialErr` via `awaitDial`) instead of re-dialing (the old
   ~25 s stack). Unreachable hosts now answer 0x001B
   ErrHostUnreachable within the client's deadline; refused dials fail
   fast with 0x000D. Regression tests: `router/route_dialfail_test.go`.
2. **Server: system-service index groups — decision: keep the clean
   0x702.** License/rtime/pciscan/eCat/registry/dc-diag are
   hardware- and runtime-specific; the Go server has no hardware to
   report, and 0x702 ErrInvalidGroup is the honest "not implemented"
   answer (fabricated data would be worse than a clean reject). Locked
   in by `server/invalidgroup_test.go`: the license groups
   0x01010004/0x01010006/0x0101000C/0x0101000D answer 0x702 to
   CmdRead/CmdWrite/CmdReadWrite.
3. **`amsudp` ADDROUTE tool — vendored as `cmd/amsudp`.** The
   connected-socket AMS UDP client — the only way ADDROUTE/SERVERINFO
   completes against the remote from this sandbox, whose egress drops
   UDP replies to unconnected sockets — is now a repo tool: its own Go
   module per the cmd/ convention, wired into `go.work` and every CI
   gate loop. The pure wire-format helpers (`buildRequest`,
   `buildAddRoutePayload`, `parseTags`, `parseNetID`) carry unit tests
   (`main_test.go`); `-remote` defaults to 127.0.0.1:48899 (the local
   router). Left out of release.yml — a diagnostic aid, not a product
   binary.
4. **Remote quirks to remember when testing (not our bugs):**
   - `registry export` → .REG header + key, then ErrInternal (1) —
     registry service restricted on this virtual PLC.
   - `file find` → 0x705 ErrInvalidSize (both `C:\` and `.` paths).
   - `netid` / `fingerprint` take an **IP** target (direct UDP
     GetRemoteAddress), not an AMS NetId.
   - Vendored AdsLib `AmsConnection::GetPending` drops response frames
     whose port is outside [30000, 30128) ("Port 0x2710 is out of
     range") — upstream limitation, note only.
5. **Destructive-command policy on the real machine.** RECONFIG
   (`state 16`, `sysserv reconfig`), `startprocess`, `registry import`,
   `file write/delete/rename`, `dc-diag activate/deactivate/clear`, and
   `rtime set-shared-cores` were deliberately skipped on the user's real
   PLC. Any future run needs explicit approval or a VM target.

### Secure ADS router gaps (2026-12-31)

Three Secure ADS gaps beyond the shipped S1–S4 (SecureOnly, TLS
S1–S4 end-to-end at `internal/integration/router/tls_test.go`) are
closed. Still deliberately out of scope: PSK/S5, client-direct
secure/S6a, and hardware keys/S6f.

1. **Listener-disable toggles.** `AmsRouter.DisableAdsTcpListening`,
   `DisableAdsTlsListening`, and `DisableAdsDiscovery` (JSON bools, plus
   `AmsRouter__DisableAds*` env overrides) switch the plain AMS, Secure
   ADS, and UDP listeners off independently — the router analog of
   TwinCAT's per-listener settings. `DisableAdsDiscovery` gates inside
   `startUDPService`, so it overrides both a configured `UdpPort` and
   cmd's `enableUDPDefault` call; library users calling `EnableUDP`
   without the toggle are unaffected. `validate()` rejects the one
   combo that would serve nothing (`AllowUnsecureAds=false` +
   `DisableAdsTlsListening`); all-listeners-disabled is *not* rejected
   (TwinCAT parity, and cmd's UDP default makes idleness undecidable in
   the library) — instead `bind()` logs a startup Warn via the new
   `anyListenerEnabled()` helper. `ConfigInfo` reports the toggles
   (`DisableTcp`/`DisableTls`/`DisableUdp`) and the cmd banner shows a
   `listen: disabled …` line. Tests:
   `router/listener_toggles_test.go`.
2. **Secure-connection failure event.** A failed Secure ADS connection
   now logs a dedicated Warn — `logSecureFailure` emits "secure
   connection failed" with `addr`/`stage`/`err`, wired into the TLS
   handshake-fail (`stage=handshake`) and connect-info-refusal
   (`stage=connect-info`) sites of `serveTLSConn` — mirroring the
   dedicated event TwinCAT raises. Tests:
   `router/secure_failure_test.go`.
3. **Unidirectional (send-only) routes.** A `RemoteConnections` entry
   with `"Unidirectional": true` (or `AddRouteUnidirectional`) dials a
   route conn marked `sendOnly`: inbound ADS *requests* arriving over it
   are refused with `ads.ErrAccessDeniedGlobal` (0x001E) while pushes,
   responses, and control frames still flow — the router analog of a
   TwinCAT send-only route. Re-adding the same NetId with a different
   `Unidirectional` value is rejected ("delete the old route first").
   Tests: `router/unidirectional_test.go`.

   Two caveats worth remembering:
   - **0x001E is this port's choice.** The exact error code TwinCAT
     returns for a refused inbound request on a send-only route is
     unverified against a real router; the comment in
     `router/dispatch.go` (`refuseInbound`) records this.
   - **Go peers never send requests over a route conn.** In this
     implementation only responses/pushes/errors flow back over a route
     conn, so the refusal is defense-in-depth for peers that *do*
     forward requests over the route socket (real TwinCAT reuses the
     route socket bidirectionally). The refusal path is therefore
     exercised by a fake peer, not by a second Go router.
   - **cmd banner limitation — resolved 2026-12-31.** `cmd/ads-router`
     now honors the listener toggles in its status lines; see the
     "cmd banner listener status" section at the end of this file.

4. **TLS cert fingerprint in discovery.** A router serving Secure ADS
   now appends its TLS leaf-cert SHA-256 fingerprint to the UDP
   discovery (SERVERINFO) response as tag 18 (`udpTagFingerprint`,
   lowercase-hex 64 chars — the canonical format C++ `GetRemoteFingerprint`
   parses and `adstool <remote> fingerprint` prints). This lets real
   TwinCAT tooling auto-populate `--tls-fingerprint` and set up a
   self-signed secure route to the Go router. The fingerprint is computed
   once at `startTLSListener` (`cacheTLSCertFingerprint`) and omitted when
   the router has no TLS identity. This closed the last wire-level route
   interop gap: DELROUTE has no wire service (local-only, matching
   `AdsDelRoute`→`DelLocalRoute`), inbound ADDROUTE is plain-only and
   byte-compatible, and secure routes are configured locally (never on the
   wire). Tests: `router/discovery_test.go`.

---

## adstool command parity (2026-12-31, continued)

User directive: every adstool command must behave 100% identically
against the Go stack, covered by tests. The three-tier plan: (A) E2E
coverage for already-working commands, (B) license/registry/rtime
index groups served identically, (C) dc-diag/ecat/pciscan protocol
handlers with synthetic responses. Tier B/C supersede the earlier
"keep the clean 0x702" decision above: real TwinCAT tooling must be
able to drive the Go stack end-to-end, and `server/invalidgroup_test.go`
is updated accordingly as each group lands.

1. **Tier A — E2E coverage for already-working commands (0ffc62b).**
   `internal/integration/adstool/startprocess_test.go` drives the real
   adstool through SYSTEMSERVICE_STARTPROCESS (IG 500): the server
   spawns the child and the test proves it by polling for a marker
   file; a second case pins the disabled-by-default refusal (non-zero
   adstool exit). `fingerprint_test.go` covers `adstool fingerprint`:
   a TLS-configured router advertises its leaf-cert SHA-256 in
   discovery tag 18 and the tool prints exactly that hex; a router
   without TLS advertises nothing and the tool fails. Cert generation
   is stdlib-only (crypto/x509 + ecdsa) — pkcs12 stays scoped to
   router/.
2. **Tier B — license/registry/rtime served (2026-12-31).** The three
   TwinCAT-only index groups now answer cleanly instead of 0x702, so the
   real adstool drives them end-to-end. Each is an honest stub: the wire
   protocol matches byte-for-byte, but the device data is synthetic or
   empty — the Go server has no hardware, license, or registry to report
   (noted in COVERAGE.md). This supersedes the "keep the clean 0x702"
   gap item above, and `server/invalidgroup_test.go` was updated to match.
   - **License: zero/empty stub (user directive).** The four license
     groups 0x01010004/0x01010006/0x0101000C/0x0101000D stay in dispatch
     but serve no license data: platform ID, system ID and volume number
     read back zero, the online-list count is 0, and name/orderNo return
     empty so the client prints N/A. `adstool license onlineinfo` thus
     warns "no license available" on stderr and exits 0. Impl:
     `server/license.go`.
   - **Registry: synthetic in-memory store.** Starts empty; paths are
     case-sensitive and enumeration sorts values by name (documented
     simplifications vs. Windows). A value write auto-creates its parent
     keys; the delete hives (206/207/208 → base 200/201/202) report code
     1 for a missing key, which the import client tolerates. The REG_DWORD
     export byte-reversal quirk (import `dword:0000002a` → export
     `dword:2a000000`) is pinned by the E2E. Impl: `server/registry.go`.
   - **RTime: synthetic CPU/latency view.** Seeds a 16-core dev machine
     (15 Windows + 1 realtime core, affinity 0xffff, 2611 MHz) with
     per-core latency {current 800+50i, maximum 1200+50i, limit 100000};
     a reset zeroes the maximum. `set-shared-cores` writes the count to
     the system-service AMS port 10000 (group 1200). Impl:
     `server/rtime.go`.
   - **Tests:** unit coverage in `server/{license,registry,rtime}_test.go`;
     E2E in `internal/integration/adstool/tierb_test.go` (tag cxx) drives
     `license`/`registry`/`rtime` through the real tool.
 3. **Tier C — dc-diag/ecat/pciscan + reserved groups served (2026-12-31).**
    The remaining TwinCAT-only index groups now answer with the approved
    "recognized, empty I/O" semantics: reads return zero-filled bytes of
    the requested size, writes succeed as no-ops, and the groups stop
    answering 0x702. The wire protocol matches a real TwinCAT device
    byte-for-byte, but the device data is synthetic — the Go server has
    no DC/EtherCAT/PCI hardware behind it (noted in COVERAGE.md). This
    completes the adstool command matrix; `server/invalidgroup_test.go`
    still only locks the genuinely unserved groups.
    - **dc-diag (IG 0x2F):** clear/activate/deactivate write at offsets
      0/1/2 with zero-size data and succeed; any other offset is
      `ErrDeviceInvalidParam`. `print` reads the 96-byte stat table
      (count/neg/pos/maxDiff + 10+10 bucket arrays) — always zeros here,
      so the deviation table prints empty and exits 0 (a real device may
      refuse print with 0x6 until activated; the synthetic group never
      does). Constants `IGrpMasterDcStat`/`DcStatOff*` in `ads/cmd.go`.
    - **EtherCAT (IG 0x5000 + 0x6/0x7/0x9):** read-only. The master
      device-count at 0x5000/0x2 reads 0, so `ecat list-masters` and
      `list-slaves` print nothing and exit 0; the slave-address and
      state-machine groups are served with zeros for shape parity.
      Writes stay 0x702 (the real device exposes no write shape).
    - **pciscan (router hardware IG 0x5, offset 0x3):** READ_WRITE
      returns a zero `SearchPciBusResNew` (3844 bytes: leFound + 64
      slots), so the tool reports "PCI devices found: 0" with exit 0.
      Only that offset is served; other offsets are
      `ErrDeviceInvalidParam`, and plain reads on the group stay 0x702.
    - **Reserved groups:** 0x4020/0x4030/0x4040 (PLC memory bits and
      image), 0xF010, 0xF020/0xF021/0xF030/0xF031 (input/output process
      images), 0xF040, 0xF050, plus the previously-undispatched symbol
      names 0xF000/0xF001/0xF002 join READ/WRITE/READ_WRITE dispatch:
      reads zero-fill, writes no-op. Constants `IGrpReserved*` in
      `ads/cmd.go`.
    - **Tests:** unit coverage in `server/tierc_test.go` (96-byte
      dc-diag print, 3844-byte PCI scan, ecat zero counts, reserved
      group matrix); E2E in `internal/integration/adstool/tierc_test.go`
      (tag cxx) drives `dc-diag`/`ecat`/`pciscan` through the real tool.
      The obsolete negative test `TestAdsToolTwinCATOnlyServicesNegative`
      in `internal/integration/server/cpp_adstool_test.go` was removed.
    - **Impl:** `server/tierc.go` + dispatch cases in
      `server/handler_ops.go`.

## Packaging test pipeline (2026-12-31)

`.github/workflows/packaging.yml` — manual (workflow_dispatch,
optional `version` input defaulting to the VERSION file) build-and-
validate pipeline for every shipped package format; nothing is
published. Jobs: **deb** (fpm, amd64+arm64, lintian + `dpkg -i`
smoke), **rpm** (fpm, x86_64+aarch64, hyphen-free version, `rpm -ivh`
smoke), **pacman** (`packaging/ci/pacman-test.sh` in an
`archlinux:latest` container: makepkg against a `git archive`
tarball of the checked-out tree, namcap lint failing on `E:` only,
`pacman -U` + `-h` smoke), **winget** (Inno Setup installer build,
winget-pkgs manifest trio generated for `PeterZerlauth.AdsRouter`
with the installer's SHA256, validated in PowerShell; publishing
stays a manual PR), **macos** (darwin arm64+amd64 tarballs,
`plutil -lint` on the launchd plist, native-binary smoke run).
Contract tests in `packaging/packaging_test.go` guard the workflow
structure and the pacman script; the pacman path was verified
end-to-end locally in docker before committing.

## Raw index group notifications (2026-12-31)

Device notifications previously only worked on symbol handles
(IGrpSymValByHnd). The real C++ client (`AdsSyncAddDeviceNotificationReqEx`,
`AdsDevice::AddNotification`) watches **any** index group, so ADD now
accepts raw IGroup/IOffset pairs per AdsDef.h semantics:

- **SERVERCYCLE** — push every `nCycleTime` (100ns units, floor 1ms →
  0x070B below).
- **SERVERONCHA** — push on change; `nCycleTime` is the server-side
  *sampling* interval (0 = purely event-driven). Raw ONCHA with an
  interval in (0, 1ms) also fails with 0x070B.
- `MaxDelay` stays ignored (client-side FIFO deadline, per AdsDef.h).

Impl: `handleAddDevNote` branches raw vs symbol; raw watches seed via
`readWatched` (OnRead hook or the built-in read path) and re-read on
every push. Change detection is shared (`takeChanged`). Event-driven raw
ONCHA watches use a `rawOnchaWatchers` fast-path counter; writes through
the OnWrite/OnReadWrite hooks, plain writes, READ_WRITE, Reconfig and
SetState call `notifyRawChanged`. IGroup 0xF005 always takes the symbol
path, so raw watches can never collide with symbol handles; ADD on an
unreadable group fails with the read error (0x0702 for unknown groups).

Client: `AddNotificationByIndex(indexGroup, indexOffset, size, mode,
cycleTime)` alongside the symbol-based `AddNotification`; both share the
`addDevNote` ADD+channel logic and now always send CycleTime (the server
ignores it for symbol ONCHA).

Deliberate deviations / known quirks:

- **Symbol ONCHA stays purely event-driven** — no sampling ticker for
  symbol watches, matching the pre-existing behaviour and tests; only
  raw watches honour a non-zero ONCHA cycleTime.
- The server rejects cycle-mode `CycleTime < 1ms`, while real TwinCAT
  treats 0 as "every task cycle". Not replicated (no task-cycle concept
  server-side); documented here for fidelity tracking.


## Client-side RECONFIG (2026-12-31)

Gap 2: the typed Go client method mirroring the C++
`SysServAccess::Reconfig` (the server side already handled the RECONFIG
control). `client.Reconfig(timeout)` reads the packed sysServ state
(0xF010 / `IGrpSysServState`, 16 bytes), writes `ADSSTATE_RECONFIG`
with the current device state, then polls until the restart counter —
bits 8..11 of the flags field, the C++ `AdsSysServState::restartCounter`
— changed and the device reports `ADSSTATE_CONFIG`; expiry returns
`ads.ErrDeviceTimeout` (0x0719).

Supporting change: `WriteControl` now parses the 4-byte payload Result.
The C++ `AdsSyncWriteControlReqEx` ignores the payload, but the Go
server reports device rejections (e.g. 0x070B for devState ≥ 20) in the
payload with a zero header ErrorCode, so a payload-blind client would
swallow them; every other Go client method already checks the Result.
Short/empty payloads stay a success (interop with servers without a
Result field).

Deliberate deviations / known quirks:

- **Poll interval 100ms instead of 1s.** The Go server reconfigures
  synchronously inside the control handler, so the first poll always
  sees the restart; 1s would only add latency (and test time).
- **`timeout <= 0` is rejected.** C++ treats timeout 0 as an immediate
  `ADSERR_DEVICE_TIMEOUT` without a single poll — a quirk, not a
  feature; the Go API validates the input instead.
- **Tolerance set.** The C++ reference tolerates AdsError 1861 and
  socket error 26 around `SetState` ("target might not answer or close
  our connection"). The Go analog (`reconfigTransientErr`) tolerates
  `ErrSyncTimeout`, `ErrClosed`, `ErrNotConnected`, `io.ErrShortWrite`
  and any `net.Error`; everything else (device/router `*ads.Error`)
  propagates.

Tests: `client/reconfig_test.go` (happy path, device rejection without
polling, initial-read failure, counter-never-changes timeout, lost-write
tolerance, transient-error predicate, non-positive timeout) and
`client/write_control_test.go`; end-to-end
`internal/integration/client/reconfig_test.go` walks
Go client → Go router → Go server: RUN → RECONFIG → CONFIG with a
bumped restart counter, devState preserved, service continues.

## Typed Tier B/C client methods (2026-12-31)

Gap 3: the typed client methods covering the real-time and system
index groups the C++ AdsLib exposes through dedicated access classes —
`RTimeAccess`, `LicenseAccess`, `ECatAccess`/`ECatMasterAccess`,
`MasterDcStatAccess`, `RouterAccess::PciScan`. Four new client files
mirror the C++ class split:

- `client/rtime.go` — `ReadRTimeCpuSettings` (group 1, offset 0xd,
  exact 32 bytes: win/nonWin CPUs, affinity mask, rtCpus, type, family,
  frequency), `ReadRTimeLatency(indexOffset, cpuID)` (atomic
  read+write: 12-byte read, 4-byte LE cpuID write; offset 0x2 reports,
  0xb zeroes the maximum), `SetSharedCores` (EXISTS guard exactly like
  the C++ — `0xFFFFFFFF` with `NonWinCPUs == 0`, or
  `sharedCores == WinCPUs` — then a 4-byte write to group 1200).
- `client/license.go` — `LicensePlatformID`/`LicenseSystemID`/
  `LicenseVolumeNo` (group 0x01010004, offsets 2/1/5),
  `LicenseOnlineInfo` (count at 0x01010006/0 then `count*48` record
  blob; a count above `(1<<31)/48` is rejected before the second read
  so the multiplication cannot wrap), `LicenseName`/`LicenseOrderNo`
  (groups 0x0101000C/0x0D, license ID rides as 16-byte write data,
  answer NUL-terminated via the shared `nulString` helper).
- `client/ecat.go` — `ListECatMasters` (count at group 0x5000/
  `IoDevOffReadCount`, ids blob `(count+1)*u16` with element 0
  repeating the count, then per master devType/name/netId; the relative
  netId is made absolute against the connected target via
  `MakeAbsolute`), `ReadECatSlaves` (count/addresses/stateMachine from
  groups 0x6/0x7/0x9, exact-size zips).
- `client/tierc.go` — `ReadDcStat` (group 0x2F/0, exact 96 bytes),
  `DcStatCommand(offset)` (zero-data write; Clear/Activate/
  Deactivate), `PciScan(pciID)` (group 5/`RouterOffSearchPciBus`,
  atomic: 8-byte vendor/device/subVendor/subSystem write, 3844-byte
  read; slot count clamped to `min(64, found, (len-4)/60)` so a
  truncated answer yields the received slots).

All methods build on the existing `Read`/`Write`/`ReadWrite`
primitives (Result-checked, clamped) and enforce the exact wire sizes
the C++ client expects — a short answer reports `ads.ErrInvalidData`.
Presentation helpers from the C++ layer (ECat state text, license
status text, the affinity-mask latency loop over all CPUs) are left
out: the Go API exposes primitives, formatting stays with the caller.

Deliberate deviations / known quirks:

- **`SetSharedCores` writes to the connected target.** The C++
  `RTimeAccess::SetSharedCores` opens a second connection to the
  system-service port 10000 and writes group 1200 there; the Go client
  is single-target by design, so the write goes to the bound device —
  the Go server serves 1200 on its own port.
- **`ListECatMasters` omits the per-master slave count.** C++
  `CountECatSlaves` opens a second connection to the master's NetId at
  port 0xFFFF; impossible for the single-target Go client, and the
  field is diagnostic only.
- **No multi-target connection support.** Both quirks above stem from
  the C++ classes opening extra connections; the Go client keeps its
  one-client-one-target invariant instead.

Tests: `client/rtime_test.go`, `client/license_test.go`,
`client/ecat_test.go`, `client/tierc_test.go` (fake-router wire-shape
and decode coverage, including the EXISTS guards, the huge-count and
bad-count guards, truncated PCI scans); end-to-end
`internal/integration/client/tierbc_test.go` walks Go client → Go
router → Go server against the synthetic services (settings, persistent
latency reset, shared-core guards, empty license table, zero dc-diag
table with accepted commands, empty EtherCAT lists, empty PCI scan).

## Windows registry client (2026-12-31)

Gap 4: the C++ `RegistryAccess` surface — enumerate, import, export,
and verify Windows registry trees over the `IGrpReg*` index groups —
plus the device-free `.REG` file codec. Two new client files:

- `client/regfile.go` — the `.REG` codec. `RegistryEntry` (Hive,
  NUL-terminated Buffer, KeyLen, Type, DataLen) with `IsKey`/
  `IsForDeletion`/`Write`; `ParseRegFile` (header/BOM/CRLF checks,
  `[hive\path]` keys, `@`/quoted value names, `hex:`/`hex(n):`/
  `dword:` data with `\` + two-space continuations); `VerifyRegFile`
  (parse + re-render, byte-identical on well-formed input); the
  `Reg*` type constants and hive names mirror the C++ mappings.
- `client/registry.go` — the device API. `EnumerateRegistry(key,
  regFlag, bufferSize)` pages `offset = regFlag; (offset &
  0xC0000000) == regFlag; ++offset` with the key path as write data,
  stopping at the device's `ErrDeviceNotFound` terminator;
  `ExportRegistry(keyPath)` renders a subtree (values at buffer
  0x800, subkeys at 0x400); `ImportRegistry(data)` writes values
  (path NUL + name NUL + type LE32 + data) and `[-Key]` deletions to
  the delete hives.

The codec mirrors the C++ `RegistryAccess` quirks verbatim so output
is byte-identical — the vendored `simple.reg` round-trips byte-for-
byte through `VerifyRegFile` (the C++ `adstool check_registry` ground
truth):

- **DWORD big-endian export.** C++ parses `dword:` into a little-
  endian-stored u32 but assembles the last four buffer bytes
  big-endian on export: `0000002a` in, `2a000000` out.
- **Hex wrap.** Lines wrap at 76 columns: the first pair carries no
  comma and no column count; thereafter every pair adds `,` + 2
  columns, and at `>= 76` the writer emits `\\\n  ` and resets the
  count to 2.
- **Sibling reversal on export.** C++ captures the pending-list front
  iterator before the child loop and front-inserts each child, so
  name-sorted children come out reversed (SubA/SubB in, SubB/SubA
  out).

Deliberate deviations (stricter than C++, accepted):

- **Strict hex parsing.** C++ feeds hex digits through a stringstream
  that silently truncates at the first non-hex character; the Go
  parser rejects invalid hex digits, empty `dword:` data, and
  `dword:` literals longer than 8 digits instead.
- **Error text.** Messages differ slightly from the C++ exception
  strings; the parse-error table in `client/registry_test.go` pins
  the Go wording.

Tests: `client/registry_test.go` (byte-identical `simple.reg` verify,
the DWORD quirk, default-value and escape round trips, a 23-case
parse-error table, fake-router enumerate/export/import wire shapes
including the not-found terminator, error propagation, and the
tolerated invalid-key delete status); end-to-end
`internal/integration/client/registry_test.go` (import → enumerate →
export → delete-subtree against the Go server registry service, plus
the vendored `simple.reg` import/verify round trip).

## Client local address getter (2026-12-31)

Gap 5: `Client.LocalAddress()` exposes the client's own AMS address as
the router sees it — NetId plus the router-allocated port — previously
private as `localAddr()`. Zero before the router handshake completes.
The C++ counterpart (`Router::GetLocalAddress`) is router-side; the Go
client mirror answers from the connection state instead. Tests: the
existing `client/client_test.go` local-address tests (zero before
`Connect`, NetId + port after), renamed to the public method.

## cmd banner listener status (2026-12-31)

The router's startup status lines claimed a listener that was not
there: `cmd/ads-router/main.go` printed "ADS Router listening on …"
whenever the router was not secure-only, even with
`DisableAdsTcpListening: true` (no plain TCP listener binds), and
printed the UDP discovery line even with `DisableAdsDiscovery: true`
(the UDP service never starts, but `UDPListenAddress()` still reports
the configured address). The config-section `listen: disabled …` line
already named the toggles, so the status section contradicted it.

Fix: extracted the status lines into `printListenStatus`
(`cmd/ads-router/banner.go`), which takes the `router.ConfigInfo`
snapshot plus the two listen addresses:

- Secure-only keeps its existing line (it wins over `DisableTcp`).
- `DisableAdsTcpListening` prints "ADS Router: plain TCP listener
  disabled (DisableAdsTcpListening)" instead of the listening line.
- The UDP line prints only when an address is configured and
  `DisableAdsDiscovery` is unset; the config section's
  `listen: disabled udp` covers the disabled case.

The toggle semantics live in the router (`bind`, `startUDPService`,
`startTLSListener`); the banner only mirrors them, so no router code
changed. Tests: `TestPrintListenStatus` in
`cmd/ads-router/banner_test.go` (five cases: plain, secure-only, TCP
disabled, UDP disabled, secure-only-over-TCP-disabled); verified live
with `DisableAdsTcpListening`/`DisableAdsDiscovery` configs.

## ads-router -show: config viewer + slim help (2026-12-31)

User request: view the current configuration on demand, and keep
`-h` a short command overview.

`ads-router -show` prints the current configuration and exits:

- With `-config <file>` the named file must exist (same error
  behavior as startup); its raw contents print under a
  `ads-router: config <path>` header.
- Without `-config`, resolution mirrors startup (`./config.json`,
  then the per-user config dir) but never creates anything —
  `showConfigPath()` in `cmd/ads-router/show.go` is the read-only
  twin of `defaultConfigPath()`. When no file exists, `-show`
  prints a zero-config note followed by the annotated schema.

The annotated "Configuration file (JSON)" schema moved out of
`usageText` into `configSchemaText` / `printConfigSchema`
(`cmd/ads-router/help.go`); `-h` now carries a short "Configuration"
pointer section instead, and `-show` reuses the schema as its
no-file fallback. `-show` runs before service ops and before the
side-effectful default-config creation, so it never binds ports,
touches the service manager, or writes files.

Tests: `TestPrintUsageCoversCommands` (slim usage keeps every flag
and the port/env notes, asserts schema keys are absent),
`TestPrintConfigSchema` (every config key documented), and
`show_test.go` (file/missing/no-trailing-newline/directory cases
plus two `go run` e2e tests); verified live in all three modes.
