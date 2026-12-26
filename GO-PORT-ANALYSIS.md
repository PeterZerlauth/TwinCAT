# Beckhoff ADS C++ Library — Analysis for the Go Port

Source analysed: `Beckhoff/ADS` (cloned into `third_party/ADS/`, MIT license) — the official
cross-platform C++ ADS client library. Module target: `github.com/PeterZerlauth/TwinCAT`.

This document maps the C++ architecture onto the intended Go project
(**router** service + **client** + **server**, one router per PC, many clients/servers).

---

## 1. What the library is (and is not)

- **Scope:** a *client* library for talking to TwinCAT/ADS devices over TCP/IP from
  non-Windows systems. It reimplements enough of the AMS stack to reach a remote
  TwinCAT **router** (port 48898) without a local TwinCAT install.
- **Key consequence:** the C++ `AmsRouter` class is an **in-process emulation of the
  router for the client side only**. There is *no* server-side implementation here —
  nothing listens on 48898 to accept/deliver requests. The real TwinCAT AMS router is
  a closed-source OS service.
- **Therefore:** the C++ repo is an excellent, authoritative reference for the
  **wire protocol**, **client behaviour**, **symbol protocol**, and **AMS addressing**.
  The Go **router** and **server** must add the server-side behaviour the C++ lib omits.

### Layer map (C++)

```
example.cpp / AdsTool          ← user-facing apps
  └─ bhf::ads::AdsDevice       ← "a route to one remote ADS server" (netId+ip+port)
       └─ AmsRouter (Router)   ← port registry + NetId→connection map + AdsRequest()
            └─ AmsConnection   ← one TCP conn to a remote router; request/response mux
                 └─ AmsSocket  ← AMS/TCP framing on a TCP socket
                      └─ AoEHeader / AmsTcpHeader / AoE*Request  ← wire structs
SymbolAccess / AdsVariable     ← typed read/write/notify built on AdsDevice
RouterAccess                   ← query the (remote) router itself, e.g. PCI scan
```

---

## 2. Wire protocol (exact)

Every ADS message travels over **TCP** (AMS router port **48898 / 0xBF02**; Secure ADS
uses 8016 + TLS). Each message is framed as:

```
┌─────────────────┬──────────────────────────────┬─────────────────────┐
│ AmsTcpHeader 6B │        AoEHeader 32B         │      payload        │
└─────────────────┴──────────────────────────────┴─────────────────────┘
```

### AmsTcpHeader (6 bytes)
| Offset | Size | Field    | Notes                                  |
|-------:|-----:|----------|----------------------------------------|
| 0      | 2    | reserved | always 0                               |
| 2      | 4    | length   | LE; = 32 (AoEHeader) + payload length  |

### AoEHeader / "AMS header" (32 bytes, all integers little-endian)
| Offset | Size | Field        | Notes                                             |
|-------:|-----:|--------------|---------------------------------------------------|
| 0      | 6    | targetNetId  | destination AMS NetId                             |
| 6      | 2    | targetPort   | destination AMS port                              |
| 8      | 6    | sourceNetId  | sender AMS NetId                                  |
| 14     | 2    | sourcePort   | sender AMS port                                   |
| 16     | 2    | cmdId        | command (see below)                               |
| 18     | 2    | stateFlags   | `0x0004` = request, `0x0005` = response           |
| 20     | 4    | length       | **payload length only** (bytes after this header) |
| 24     | 4    | errorCode    | 0 in requests; ADS error code in responses        |
| 28     | 4    | invokeId     | request/response correlation id (skips 0)         |

- `AmsNetId` = 6 bytes, conventionally printed as `a.b.c.d.e.f` (first 4 = IPv4,
  last 2 usually `1.1`). Example PLC NetId: `192.168.0.2.1.1`.
- **Request/response matching:** client sends `invokeId=N`; the response echoes
  `invokeId=N` in the header and carries the result/errorCode. The C++ lib allows one
  outstanding request **per AMS port** per connection (`queue[128]` indexed by port).

### Command IDs (cmdId)
| Value | Name                | Purpose                                   |
|------:|---------------------|-------------------------------------------|
| 0x01  | READDEVICEINFO      | device name + version                     |
| 0x02  | READ                | read data at indexGroup/indexOffset       |
| 0x03  | WRITE               | write data                                |
| 0x04  | READSTATE           | ADS state + device state                  |
| 0x05  | WRITECONTROL        | set ADS/device state                      |
| 0x06  | ADDDEVICENOTE       | register a notification                   |
| 0x07  | DELDEVICENOTE       | remove a notification                     |
| 0x08  | DEVICENOTE          | **server→client** notification push       |
| 0x09  | READWRITE           | combined read+write                       |

### Request/response payloads (after the 32B header)
- **READ** req: `AoERequestHeader{ u32 indexGroup, u32 indexOffset, u32 length }` (12B).
  Resp: `u32 result` + data.
- **WRITE** req: `AoERequestHeader` (12B) + data. Resp: `u32 result`.
- **READWRITE** req: `AoEReadWriteReqHeader{ u32 group, u32 offset, u32 readLen, u32 writeLen }` (16B)
  + writeData. Resp: `u32 result` + `u32 readLen` + readData.
- **READSTATE** req: empty. Resp: `u16 adsState, u16 devState` (+ `u32 result` prefix).
- **WRITECONTROL** req: `AdsWriteCtrlRequest{ u16 adsState, u16 devState, u32 len }` + data.
- **READDEVICEINFO** req: empty. Resp: `u32 result` + `AdsVersion{u8 ver,u8 rev,u16 build}` + 16-byte name.
- **ADDDEVICENOTE** req: `{ u32 group, u32 offset, u32 cbLength, u32 transMode, u32 maxDelay, u32 cycleTime, 16B reserved }`.
  Resp returns a `u32` notification handle.
- **DELDEVICENOTE** req: `u32 hNotification`.
- **DEVICENOTE** (push): `AdsNotificationHeader{ u64 nTimeStamp, u32 hNotification, u32 cbSampleSize }` + sample.

### Index groups (symbol access — the heart of client/server data)
| Group    | Name                | Use                                        |
|---------:|---------------------|--------------------------------------------|
| 0xF000   | SYMTAB              | (deprecated) symbol table                  |
| 0xF001   | SYMNAME             | symbol name by handle                      |
| 0xF002   | SYMVAL              | symbol value by handle                     |
| 0xF003   | SYM_HNDBYNAME       | get handle from symbol name                |
| 0xF004   | SYM_VALBYNAME       | value by symbol name                       |
| 0xF005   | SYM_VALBYHND        | value by handle (fast path)                |
| 0xF006   | SYM_RELEASEHND      | release a handle                           |
| 0xF007   | SYM_INFOBYNAME      | symbol info                                |
| 0xF009   | SYM_INFOBYNAMEEX    | full symbol entry (name/type/comment)      |
| 0xF00B   | SYM_UPLOAD          | upload all symbols (blob of entries)       |
| 0xF00C   | SYM_UPLOADINFO      | symbol count + blob size                   |
| 0xF100   | DEVICE_DATA         | device state/name; offsets 0x0=adsState,0x2=devState |

A symbol blob entry (`AdsSymbolEntry`, 24B header): `entryLength, iGroup, iOffs, size,
dataType, flags, nameLength, typeLength, commentLength`, then NUL-terminated name, type,
comment. `dataType` codes seen in the lib: `0x2 INT, 0x3 DINT, 0x4 REAL, 0x5 LREAL,
0x11 BYTE, 0x12 WORD/UINT, 0x13 DWORD/UDINT, 0x15 LWORD/ULINT, 0x21 BOOL`.

### AMS ports & error codes
- Local AMS ports: **30000 + 0..127** (`PORT_BASE=30000`, `NUM_PORTS_MAX=128`).
- Well-known server ports: PLC `801`, PLC TC3 `851`, IO `300`, NC `500`, …
- Error classes: global `0x00xx` (e.g. `0x07` missing route), router `0x05xx`,
  ADS device/client `0x07xx` (e.g. `0x10` symbol not found, `0x45` sync timeout).

---

## 3. The router model (your key question)

Your model — *"the AMS router is the main service where clients and routers register,
one router on each PC, but more servers and more clients possible"* — matches how the
real TwinCAT AMS stack works:

```
        PC A                              PC B
┌───────────────────────────┐   ┌───────────────────────────┐
│  AMS Router (1 per PC)    │   │  AMS Router (1 per PC)    │
│  listens TCP :48898       │◄──┤  listens TCP :48898       │
│                           │   │                           │
│  ┌──────┐  ┌──────┐       │   │  ┌──────────────┐         │
│  │client│  │server│       │   │  │ PLC runtime  │         │
│  │port  │  │port  │       │   │  │ (AMS port)   │         │
│  └──────┘  └──────┘       │   │  └──────────────┘         │
└───────────────────────────┘   └───────────────────────────┘
```

- Each PC runs **one** router; it owns the AMS port namespace and TCP :48898.
- **Clients** open a local AMS port and send requests addressed to a remote NetId; the
  router forwards over the configured route.
- **Servers** register a local AMS port and receive requests addressed to it.
- **Routers** peer with each other to forward between machines.

### How the C++ lib represents this (client side only)
`AmsRouter` (in `standalone/AmsRouter.cpp`) is the client's *local* stand-in:
- `OpenPort()/ClosePort()` — allocate/release a local AMS port (30000+i).
- `AddRoute(netId, gateway)` — establish/reuse a TCP connection to a remote router's
  :48898; keeps `mapping[netId] → AmsConnection` with ref-counting and TLS awareness.
- `AdsRequest(request)` — look up the connection for `request.destAddr.netId`, fill in
  source addr via `GetLocalAddress(port)`, hand to `AmsConnection::AdsRequest`.
- `AmsConnection` — owns the socket, an `invokeId` counter, a per-port response queue,
  and a receiver goroutine/thread that demultiplexes responses (and DEVICENOTE pushes).

**Gap to flag:** this is entirely *outbound*. The C++ lib never *accepts* a connection
or *serves* a port. So the Go **router** and **server** are net-new behaviour; the C++
code tells us the *frame format and semantics* they must implement, not their control
plane.

---

## 4. Client flow (from the C++ code)

1. `AddLocalRoute(targetNetId, gateway)` → TCP connect to target's :48898.
2. `AdsPortOpenEx()` → allocate a local AMS port.
3. Build an `AdsDevice{gateway, netId, port}` (the "route").
4. Read/write:
   - by handle: `GetHandle(symbolName)` (SYM_HNDBYNAME) → `ReadReqEx2`/`WriteReqEx`
     on SYM_VALBYHND, or
   - by name directly (SYM_VALBYNAME), or
   - enumerate: SYM_UPLOADINFO + SYM_UPLOAD → parse `AdsSymbolEntry`s.
5. Notifications: `AdsSyncAddDeviceNotificationReqEx` (group/offset + attrib + callback)
   → server pushes DEVICENOTE frames; a dispatcher ring-buffer + thread invokes the callback.
6. State: `ReadState` / `WriteControl` on DEVICE_DATA.

`AdsVariable<T>` is a typed wrapper: resolves a handle once, then `Read`/`Write` of `sizeof(T)`.

---

## 5. Server flow & what the Go port must add

The C++ lib has **no server**. For the Go **server** to be useful it must:
- Register an AMS port with the router (or *be* the router's served endpoint).
- Accept inbound AMS frames and implement the **request side** of each cmdId:
  - READ/WRITE/READWRITE against an in-memory symbol table,
  - READSTATE/WRITECONTROL against a state machine,
  - ADD/DELDEVICENOTE + emitting DEVICENOTE pushes,
  - READDEVICEINFO (name/version).
- Maintain the symbol table that SYM_UPLOAD/INFOBYNAMEEX expose (so clients can discover it).

A minimal TwinCAT-like server would expose a few typed variables (e.g. `MAIN.byByte`,
matching `PLC-TestProject/`) so the existing client examples work against it.

---

## 6. Notification flow

- Client → server: ADDDEVICENOTE(group, offset, cbLength, transMode, maxDelay, cycleTime).
- Server allocates a notification handle, returns it; later pushes DEVICENOTE frames to
  the client's source port.
- Client demuxes by `(targetPort, sourceAms)` → per-port dispatcher → ring buffer →
  callback thread. `transMode`: SERVERCYCLE (periodic) vs SERVERONCHA (on change).

---

## 7. Mapping to Go packages (repo-root, per your choice)

```
github.com/PeterZerlauth/TwinCAT
├─ ads/        ← shared protocol: NetId, Addr, headers, cmdId, index groups,
│                error codes, frame encode/decode (the wire structs above)
├─ router/     ← AMS router service: listen :48898, port registry, route table,
│                frame dispatch local↔remote, router↔router forwarding
├─ client/     ← ADS client: dial router, open port, read/write symbols,
│                notifications  (port of AdsDevice + AmsRouter client side)
├─ server/     ← ADS server: register port, symbol table, handle cmdIds,
│                notifications  (net-new; mirrors what a PLC runtime does)
└─ cmd/        ← thin mains: adsrouter, adsclient, adsserver (+ maybe a mock)
```

Shared `ads` package keeps the wire format in one place so router/client/server agree.

---

## 8. Open design questions (decide before coding)

1. **Router↔client/server transport.** Do client/server talk to the router over the
   **AMS protocol itself** (network, like real TwinCAT), or link it **in-process** (like
   the C++ standalone lib)? Recommend: AMS-over-TCP for fidelity + distribution, with an
   in-process option later.
2. **Port registration control plane.** Real TwinCAT uses a private API. For Go we can
   define a simple registration mechanism (AMS command or Go-native API). Needs a decision.
3. **Scope of first working slice.** Recommend: `ads` wire pkg + in-memory `server` +
   `client` speaking to it over a real socket on localhost, with a mock/test to prove
   round-trips — no physical PLC required. Router forwarding can come next.
4. **Secure ADS (TLS)** — in or out of scope initially? (C++ lib supports it; recommend deferring.)
5. **Notifications** — include in the first slice or defer to a second pass?

---

## 9. Suggested first milestone

A vertical slice that proves the protocol end-to-end:
- `ads`: NetId/Addr, AoEHeader+AmsTcpHeader encode/decode, cmdId & index-group constants, error codes.
- `server`: in-memory symbol table + READ/WRITE/READSTATE/READDEVICEINFO handling.
- `client`: dial, open port, read/write a symbol by name.
- a `cmd`/test that runs server+client on localhost and asserts a value round-trips.

Then add notifications, then the router service + forwarding.

---

## 10. Component-by-component deep dive

Every meaningful C++ unit, its role, and its Go counterpart. "Scope" =
**in** (build now) / **defer** (later) / **out** (never, for this project).

### 10.1 Framing & connection layer

| C++ unit | File | Role | Go counterpart | Scope |
|----------|------|------|----------------|-------|
| `AmsTcpHeader` | `AmsHeader.h` | 6B TCP length prefix | `ads.Header`/codec | in |
| `AoEHeader` | `AmsHeader.h` | 32B AMS header | `ads.AoEHeader` | in |
| `AoE*Request`/`Response` | `AmsHeader.h` | per-command payload structs | `ads` request builders | in |
| `Frame` | `Frame.h/.cpp` | growable byte buffer, prepend/pop | `bytes.Buffer` / `[]byte` | in (as `[]byte`) |
| `AmsSocket` | `AmsSocket.h`, `standalone/AmsSocket.cpp` | AMS framing over a TCP socket | `router`/`client` conn read/write | in |
| `TcpSocket`/`read`/`write` | `Sockets.h/.cpp`, `wrap_socket.h` | low-level socket I/O | `net.Conn` | in (stdlib) |
| `AmsConnection` | `AmsConnection.h`, `standalone/AmsConnection.cpp` | one TCP conn, request/response mux, receiver loop | `client` conn + `router` per-conn reader | in |
| `AmsRequest`/`AmsResponse` | `AmsConnection.h` | request ctx + invokeId/response wait | `client` request struct + `chan`/cond | in (sync: chan) |
| `AmsPort` | `AmsPort.h`, `standalone/AmsPort.cpp` | local port slot + timeout + notify map | `router` port registry entry | in |
| `AmsRouter` | `AmsRouter.h`, `standalone/AmsRouter.cpp` | port registry + NetId→conn map + `AdsRequest` | `router` core (the service) | in |
| `Router` (abstract) | `Router.h` | `PORT_BASE=30000`, `NUM_PORTS_MAX=128`, `GetLocalAddress` | constants in `ads` + `router` | in |
| `VirtualConnection` | `AdsNotification.h` | `(targetPort, AmsAddr)` key for notify demux | notify demux key (defer) | defer |

**Notes**
- `Frame` is a downward-growing buffer (`m_Pos` moves toward the start as you
  `prepend`). In Go we don't need that trick — build payloads bottom-up into a
  `[]byte` and prepend the 32B header + 6B TCP prefix at the end. Simpler and flat.
- `AmsConnection` runs **one receiver goroutine/thread** per connection that
  demultiplexes responses by `invokeId` + `targetPort` and pushes DEVICENOTE frames
  to dispatchers. The Go **client** can stay synchronous (one request at a time per
  port), so it can use a simple `chan *Response` or `sync.Cond` instead of a full
  mux — but the **router/server** still need a reader loop per inbound connection.
- `AmsConnection::Write` reserves a per-port response slot (`queue[port-30000]`)
  via CAS; only **one outstanding request per port** is supported. Keep that
  constraint in the Go client for simplicity (matches "client need not be async").

### 10.2 Client / API layer

| C++ unit | File | Role | Go counterpart | Scope |
|----------|------|------|----------------|-------|
| C API `AdsSync*ReqEx` | `AdsLib.h`, `standalone/AdsLib.cpp` | sync read/write/state/notify primitives | `client` methods | in |
| `AdsDevice` | `AdsDevice.h/.cpp` | "a route to one remote server": opens port, holds `AmsAddr`, exposes Read/Write/State/Handle | `client.Client` | in |
| `AdsVariable<T>` | `AdsVariable.h` | typed read/write via a cached handle | `client` typed helpers (optional) | defer |
| `SymbolAccess` | `SymbolAccess.h/.cpp` | enumerate symbols, read/write by name, type-aware decode | `client` symbol helpers | in |
| `AdsSymbolEntry::Parse` | `SymbolAccess.cpp` | parse symbol upload/info blob | `ads.ParseSymbolEntry` | in |
| `GatewayConfig` | `GatewayConfig.h` | host[:port], connect timeout, TLS | `client`/`router` config struct (host, timeout) | in (no TLS) |
| `TlsConfig` | `TlsConfig.h` | Secure ADS settings | — | out (defer) |
| `AdsException` | `AdsException.h` | error carrying ADS return code | `ads.Error` (code + message) | in |

### 10.3 Symbol access deep dive (the data plane)

Symbol access is what clients actually use. Two paths exist:

**Path A — by name (simple, slow):** every read/write carries the symbol name
(`ADSIGRP_SYM_VALBYNAME`, 0xF004). The server resolves the name each time.
Fine for rare reads, wasteful for polling.

**Path B — by handle (fast):** resolve name→handle once
(`ADSIGRP_SYM_HNDBYNAME`, 0xF003) → returns a `u32` handle → every read/write
uses `ADSIGRP_SYM_VALBYHND` (0xF005) with that handle. Release with
`ADSIGRP_SYM_RELEASEHND` (0xF006). This is what `AdsDevice::GetHandle` +
`AdsVariable<T>` do.

**Handle semantics (important for the Go server):**
- A handle is an index into the server's symbol table (or an opaque token).
- Handles are per-client-session in real TwinCAT; a client must not leak them
  across routers. Simplest Go server design: handle = 1-based index into the
  symbol table slice, released on RELEASEHND or connection close.

**Discovery (upload):** clients enumerate the whole symbol table via
`SYM_UPLOADINFO` (0xF00C) → `{ u32 count, u32 size }` then `SYM_UPLOAD`
(0xF00B) → blob of `AdsSymbolEntry`s. Each entry:
```
u32 entryLength      // total size of this entry incl. strings
u32 iGroup           // index group (usually SYM_VALBYHND=0xF005 or 0xF003)
u32 iOffs            // index offset (handle for VALBYHND, name-hash for HNDBYNAME)
u32 size             // size of the value in bytes
u32 dataType         // type code (see below)
u32 flags            // bit 0 = writable, bit 1 = retention...
u32 nameLength       // incl. NUL
u32 typeLength       // incl. NUL
u32 commentLength    // incl. NUL
name[typeLength] type[] comment[]   // NUL-terminated strings
```
`dataType` codes observed in the library: `0x1 BOOL`, `0x2 INT`, `0x3 DINT`,
`0x4 REAL`, `0x5 LREAL`, `0x11 BYTE`, `0x12 WORD/UINT`, `0x13 DWORD/UDINT`,
`0x15 LWORD/ULINT`, `0x21 SREAL`... (full list in `SymbolAccess.cpp` /
TwinCAT docs; the Go server can start with a handful: BOOL, SINT/INT/DINT,
REAL/LREAL, BYTE/WORD/DWORD/LWORD, STRING).

**Go server design implication:** the symbol table is the only state. Each
symbol = `{ Name, Type, Value []byte, Writable bool, Flags }`. Handle
allocation is trivial. `SYM_UPLOAD` just serializes the table into the blob
format above.

### 10.4 Router internals deep dive (what the Go router must replicate + add)

The C++ `AmsRouter` (client-side emulation) does exactly these things; the Go
router service must do all of them **plus accept inbound connections**:

From `standalone/AmsRouter.cpp`:
1. **Port allocation:** `OpenPort()` scans `30000..30127` for a free slot
   (`m_PortInUse[]` bitmask), returns the port; `ClosePort()` frees it.
   → Go: `ports [128]bool` + mutex.
2. **Route cache:** `AddRoute(netId, gw)` looks up `mapping[netId]`; if absent,
   dials `gw.host:48898`, creates an `AmsConnection`, stores it with refcount
   + TLS flag. `DelLocalRoute` decrements; last user closes the connection.
   → Go: `routes map[AmsNetId]*route{conn, refs, remoteNetId}`.
3. **Request dispatch:** `AdsRequest(req)` → find route by `req.destAddr.netId`
   → stamp `sourceAddr` from `GetLocalAddress(port)` → `conn.AdsRequest()`.
   → Go: same, plus the **inbound** side: a frame arriving on a listener conn
   whose `targetPort` is a locally registered server → hand to that server.
4. **Connection-attempt waiting:** `AddRoute` can wait for an in-flight dial
   (`m_ConnectionAttempt`) so two threads don't dial the same NetId twice.
   → Go: per-NetId `sync.Once`-style guard or a `map[netId]*pending`.

**What the Go router adds (net-new, no C++ reference):**
- **Listen on :48898** and accept inbound connections from remote routers,
  clients and servers.
- **Port registration protocol:** how a client/server announces "I own port N
  at NetId X". Real TwinCAT uses a private API; we define a minimal one —
  either (a) a small Go-native handshake on connect, or (b) reuse an ADS cmdId.
  Decision needed; simplest is a dedicated command in the `ads` package
  (e.g. `REGISTER_PORT`) or letting the router infer registration from the
  `sourceAddr` of the first frame.
- **Forwarding:** frame for remote NetId → look up route → write to that
  route's conn; response from remote router → match by invokeId+port → deliver
  to the local client conn. This is exactly `AmsConnection`'s receiver loop,
  but running *server-side*.
- **NetId assignment:** the router has one NetId (its own); clients/servers
  get NetId = router's NetId, distinguished by AMS port. (Matches TwinCAT.)

### 10.5 Notification model deep dive (phase 2)

From `AdsNotification.h`, `NotificationDispatcher.h/.cpp`, `standalone/AdsLib.cpp`:

1. Client calls `AdsSyncAddDeviceNotificationReqEx(port, destAddr, group,
   offset, length, transMode, ...)` → server allocates `hNotification`.
2. `transMode`: `ADSTRANSMODE_CYCLIC` (0x01, server pushes every cycle or on
   change) vs `ADSTRANSMODE_ONCHANGE` — in practice servers push on change for
   ONCHANGE and periodically for CYCLIC; `maxDelay`/`cycleTime` parameters hint
   at the cadence.
3. Server pushes a **DEVICENOTE** frame (cmdId 0x08) *unsolicited* — no
   matching request — to the client's source port. Payload:
   `AdsNotificationHeader{ u64 nTimeStamp, u32 hNotification, u32 cbSampleSize }`
   + `cbSampleSize` bytes of data.
4. Client demuxes: key = `(targetPort, sourceAms)` → `VirtualConnection` →
   finds the `Notification` by `hNotification` → copies sample into the
   ring buffer → a dedicated thread pops and invokes the user callback.
5. Cleanup: `AdsSyncDelDeviceNotificationReqEx` removes it server-side;
   `NotificationDispatcher::Erase` removes it client-side.

**Go phase-2 design (implemented — `client/notify.go`):** the sync client
exposes `Notifications(dst, name, transMode, cycleTime) (uint32,
<-chan ads.Sample, error)` plus `DelNotification(dst, handle)`, fed by the
connection's reader loop (DEVICENOTE frames classified by cmdId first, then
matched by hNotification). No ring buffer / dispatcher thread needed — one
reader goroutine per connection pushing into buffered channels (drop-oldest
on overflow) is simpler and still synchronous from the user's view.

### 10.6 Error handling model

C++ uses `long` return codes (0 = `ADSERR_NOERR`, non-zero = error) plus
`AdsException` for the throwing layers. Verified values from
`standalone/AdsDef.h` (three code families):

- **Global** (`ERR_GLOBAL = 0x0000`): `0x0006` target port not found (ADS
  server not started), `0x0007` missing route (target machine not found),
  `0x0019` no memory, `0x001A` TCP send error.
- **Router** (`ERR_ROUTER = 0x0500`): `0x0506` port already in use,
  `0x0507` port not registered, `0x0508` max ports/queues reached.
- **Device/ADS** (`ERR_ADSERRS = 0x0700`): `0x0701` service not supported,
  `0x0702` invalid index group, `0x0703` invalid index offset, `0x0704`
  invalid access (read/write not permitted), `0x0705` invalid size,
  `0x0706` invalid data, `0x0708` device busy, `0x070A` no memory,
  `0x070B` invalid parameter, `0x070C` not found, `0x070F` exists,
  `0x0710` **symbol not found**, `0x0711` symbol version invalid,
  `0x0712` invalid state, `0x0713` transmode not supported,
  `0x0714` notification handle invalid, `0x0719` device timeout,
  `0x0723` access denied.
- **Client** (`0x0740+`): `0x0741` invalid parameter, `0x0743` var connection
  in use, `0x0744` duplicate invokeId, `0x0745` **sync timeout**,
  `0x0748` **port not open**, `0x0749` no AMS address, `0x0750` sync
  internal error, `0x0751` hash overflow, `0x0752` hash key not found,
  `0x0753` no more symbols in cache, `0x0754` invalid response,
  `0x0755` sync port locked.

**Go design:** define `type Error struct { Code uint32; Op string }` with
`Error() string`, and map the common codes to sentinel errors
(`ErrSymbolNotFound` = 0x0710, `ErrPortNotOpen` = 0x0748, ...) via
`errors.Is`. The wire `errorCode` field in the AoEHeader carries these codes —
requests always send 0, responses carry the code. Keep a single
`ads/errors.go` (verified table lives in `ads/roadmap.md` A4).

### 10.7 Concurrency & lifecycle summary (Go target)

| Component | Goroutines | Sync primitive |
|-----------|-----------|----------------|
| `client` (sync) | 1 reader per conn | `chan *AoEHeader` or `sync.Cond` for response wait; user calls block |
| `router` | 1 listener + 1 reader per inbound conn + 1 reader per route | mutex-guarded maps for ports/routes |
| `server` | 1 reader per inbound conn (served by router) | none needed if router delivers frames synchronously; else small queue |
| notifications (phase 2) | reader pushes | buffered `chan` per notification |

One outstanding request per port per connection (matching C++ constraint) keeps
the client trivially synchronous: `send → wait chan → receive`.

---

## 11. Proposed Go API sketch (signatures, not implementation)

> **Historical sketch.** These signatures are the first proposal from the
> initial analysis, not the current API. The client is now target-bound
> (`Connect(netId, port)`; operations take no `dst Addr`), the router
> exposes `Start`/`Run`/`Address`/`Stop`/`Name` (no `ListenAndServe`),
> and the server is `NewServer(name string, port uint16) *Server`. The
> live surface is documented in the package docs and roadmap.md.

```go
// ---- ads ----
type NetId [6]byte
func ParseNetId(s string) (NetId, error)        // "192.168.0.2.1.1"
func (n NetId) String() string
func NetIdFromIP(ip net.IP) NetId

type Addr struct { NetId NetId; Port uint16 }

type Header struct {                       // AoEHeader, 32 bytes
    TargetNetId NetId; TargetPort uint16
    SourceNetId NetId; SourcePort uint16
    CmdId uint16; StateFlags uint16
    Length uint32; ErrorCode uint32; InvokeId uint32
}
func EncodeFrame(h Header, payload []byte) []byte      // TCP prefix + AoE + payload
func DecodeFrame(r io.Reader) (Header, []byte, error)  // reads both headers + payload

const (
    CmdRead uint16 = 0x02; CmdWrite = 0x03; CmdReadState = 0x04
    CmdWriteControl = 0x05; CmdAddDevNote = 0x06; CmdDelDevNote = 0x07
    CmdDevNote = 0x08; CmdReadWrite = 0x09; CmdReadDeviceInfo = 0x01
)
const (
    IGrpSymVal = 0xF002; IGrpSymHndByName = 0xF003; IGrpSymValByName = 0xF004
    IGrpSymValByHnd = 0xF005; IGrpSymReleaseHnd = 0xF006
    IGrpSymInfoByNameEx = 0xF009; IGrpSymUpload = 0xF00B; IGrpSymUploadInfo = 0xF00C
    IGrpDeviceData = 0xF100
)

type Error struct { Code uint32 }
func (e *Error) Error() string
var ErrSymbolNotFound = &Error{0x0610} /* etc. */

type SymbolEntry struct { Name, Type, Comment string; DataType uint32; Size uint32; Flags uint32 }
func ParseSymbolEntries(blob []byte) ([]SymbolEntry, error)

// ---- client (target-bound: Connect binds the target once; ops carry no dst) ----
type Client struct { ... }
func NewClient() *Client
func (c *Client) Connect(netId string, port uint16) error   // bind target device (was Dial+OpenPort)
func (c *Client) Close() error
// typed, name-based — the primary surface:
func (c *Client) Read(name string) (any, error)
func (c *Client) Write(name string, v any) error
// raw group/offset and handle forms:
func (c *Client) ReadGroup(group uint16, offset, size uint32) ([]byte, error)
func (c *Client) WriteGroup(group uint16, offset uint32, data []byte) error
func (c *Client) ReadByHandle(handle, size uint32) ([]byte, error)
func (c *Client) WriteByHandle(handle uint32, data []byte) error
func (c *Client) CreateVariableHandle(name string) (uint32, error)
func (c *Client) DeleteVariableHandle(handle uint32) error
// device, state and symbol metadata:
func (c *Client) GetState() (State, error)
func (c *Client) SetState(st State, data ...byte) error
func (c *Client) ReadDeviceInfo() (DeviceInfo, error)
func (c *Client) ListSymbols() ([]ads.SymbolEntry, error)
func (c *Client) DataTypes() ([]uint32, error)
func (c *Client) SymbolInfo(name string) (ads.SymbolEntry, error)
func (c *Client) DownloadSymbols(entries []ads.SymbolEntry) error
// also present: ReadArray/WriteArray, ReadStruct/WriteStruct, InvokeRpcMethod,
// Notifications/DelNotification, the file service (OpenFile/Read/Write/
// DeleteFile/RenameFile/Find*), StartProcess/SetNumProc and Timeout/SetTimeout.

// ---- router ----
type Router struct { ... }
func NewRouter(configPath string) (*Router, error)
func NewRouterWithNetId(netId ads.NetId, listenAddr string) *Router
func (r *Router) Start() error                     // bind + serve (was ListenAndServe)
func (r *Router) Run() error                       // blocking twin for the main goroutine
func (r *Router) Stop() error
func (r *Router) Wait()
func (r *Router) ListenAddr() string
func (r *Router) AddRoute(netId ads.NetId, gateway string) error
func (r *Router) AddRouteWithTLS(netId ads.NetId, gateway string, tlsConfig *TlsConfig) error
func (r *Router) DelRoute(netId ads.NetId) error

// ---- server ----
type Server struct { ... }
func NewServer(name string) *Server
func (s *Server) AddSymbol(name string, dataType uint32, value []byte, writable bool) error
func (s *Server) Start() error                          // serve standalone
func (s *Server) StartWithRouter(routerAddr string) error  // attach to a running router
func (s *Server) Stop()
func (s *Server) Serve(conn net.Conn) error             // per-inbound-conn handler (still present)
```

Design notes:
- `Read`/`Write` take an explicit `dst Addr` (NetId+port) — mirrors C++
  `AdsDevice` addressing and lets one client talk to many targets.
- No context parameters in the first slice (keep it flat); timeouts can be
  set on the `Client` struct later if needed.
- Typed helpers (`WriteByName` with `any`) live in the client only; the wire
  layer stays `[]byte`.

---

## 12. Test & validation plan

1. **Unit — codec:** round-trip `EncodeFrame`/`DecodeFrame` against known byte
   vectors; verify LE layout, length fields, reserved=0.
2. **Unit — NetId:** parse/format round-trips, invalid input, `NetIdFromIP`.
3. **Unit — symbol blob:** parse a hand-built blob (name/type/comment strings,
   NUL termination, entryLength arithmetic).
4. **Integration — localhost loop:** start `router` + `server` (in-process or
   two processes) on 127.0.0.1; client opens a port, resolves a handle by
   name, reads/writes, asserts values round-trip and error codes propagate
   (e.g. unknown symbol → `ErrSymbolNotFound`).
5. **Integration — cross-router:** two router processes on different ports,
   each with a server; client on router A reads from server on router B
   (tests forwarding).
6. **Interop (stretch):** point the Go client at a real TwinCAT PLC if one is
   ever available; compare with the C++ `AdsTool`/`example` output.

Milestones in `roadmap.md` map onto items 1–5 above. The detailed,
case-by-case blueprint derived from the C++ test suites is in **§14**.

---

## 13. Complete file inventory (every file in `third_party/ADS/`)

Verdicts: **IN** = build now · **DEFER** = phase 2+ · **OUT** = never (for this project).

### 13.1 `AdsLib/` — shared core

| File | Purpose | Verdict | Go counterpart |
|------|---------|---------|----------------|
| `AdsDef.h` | Platform selector: includes `standalone/AdsDef.h` or `TwinCAT/AdsDef.h` | OUT | build-time choice, Go has no equivalent need |
| `AdsDef.cpp` | NetId compare/print, `make_AmsNetId`, `makeAbsolute` | IN | `ads/netid.go` (A1) |
| `AdsLib.h` | Facade: C API (`AdsSync*ReqEx`) + `bhf::ads` route API; includes standalone or TwinCAT impl | IN (concepts) | `client` API shape + `ads` request builders |
| `AdsLib.cpp` | Route management impl: `AddLocalRoute`, `AddRemoteRoute` (UDP broadcast discovery), `GetRemoteAddress`, `GetRemoteFingerprint` | DEFER | discovery is OUT (config-driven routes); route semantics → `router` |
| `AdsDevice.h/.cpp` | "Route to one remote server": port + NetId + Read/Write/State/Handle/Notify | IN (concepts) | `client.Client` (C1–C7) |
| `AdsException.h` | Exception carrying ADS error code | IN (concept) | `ads.Error` (A4) |
| `AdsVariable.h` | Typed read/write wrapper with cached handle | DEFER | optional client sugar |
| `AdsNotification.h` | Notification struct (VirtualConnection key, ring-buffer payload) | DEFER | phase-2 notifications |
| `AdsNotificationOOI.h` | OOI notification wrapper (lifetime-bound subscriptions) | DEFER | phase-2 notifications |
| `AmsHeader.h` | `AmsTcpHeader`, `AoEHeader`, all `AoE*Request/Response` structs | IN ⭐ | `ads/header.go` + `ads/frame.go` (A5–A6) |
| `AmsConnection.h` | Connection abstraction: request/response mux, invokeId, per-port queue | IN (concepts) | `client` request core + `router` route reader |
| `AmsPort.h` | Port slot: number, timeout, notification dispatchers | IN (concepts) | `router/port.go` (R2) |
| `AmsRouter.h` | Router abstraction: ports, routes, `AdsRequest` | IN (concepts) | `router` package (R1) |
| `AmsSocket.h` | AMS framing over socket: Write prepend, ReadHeader skip-mismatch | IN (concepts) | `ads/frame.go` IO side (A6) |
| `Frame.h/.cpp` | Growable downward-growing byte buffer | OUT | Go `[]byte` / `bytes.Buffer` |
| `GatewayConfig.h` | Gateway host[:port], connect timeout, TLS config | IN (concept) | client/router config (R7, C1) |
| `Router.h` | `PORT_BASE=30000`, `NUM_PORTS_MAX=128`, `GetLocalAddress` | IN | `ads` constants (A2) |
| `RingBuffer.h` | SPSC lock-free byte ring (notifications) | DEFER | phase 2: Go channel or mutex ring |
| `Semaphore.h` | Counting semaphore (mutex+condvar) | IN (concept) | Go `chan`/`sync` |
| `Sockets.h/.cpp` | addrinfo resolution, IPv4 helper, Socket/TcpSocket/UdpSocket with select timeouts, deadline connect | IN (concept) | Go `net` (Dialer, deadlines) |
| `SymbolAccess.h/.cpp` | Symbol entry parse, read/write by name, type decode | IN ⭐ | `ads/symbol.go` (A7) + client symbol ops (C3) |
| `NotificationDispatcher.h` | Dispatcher map + ring + thread for notifications | DEFER | phase 2 |
| `wrap_endian.h` | `letoh`/`htole` LE helpers | IN (concept) | `encoding/binary.LittleEndian` |
| `wrap_socket.h` | Winsock/POSIX compat layer | OUT | Go `net` subsumes it |
| `wrap_registry.h` | Windows registry constants for non-Windows builds | OUT | — |
| `Log.h/.cpp` | Global logger (level filter → stderr) | OUT | `error` returns; `log/slog` later if wanted |
| `TlsConfig.h` | Secure ADS config (NONE/SHARED_CA/SELF_SIGNED) | DEFER | phase 2 TLS |
| `TlsSocket.h` | TLS AMS socket + `TlsConnectInfo` wire struct | DEFER | phase 2 TLS |

### 13.2 `AdsLib/standalone/` — the implementation we port from

| File | Purpose | Verdict | Go counterpart |
|------|---------|---------|----------------|
| `AdsDef.h` | **All protocol constants**: cmd ids, index groups, error codes, AMS ports, structs (`AmsNetId`, `AmsAddr`, `AdsVersion`, `AdsSymbolEntry`, notification types) | IN ⭐ | `ads` package constants (A2–A4, A7) |
| `AdsLib.cpp` | Singleton `AmsRouter` + C API impl (`AdsSync*ReqEx` → `AdsRequest`) | IN (concepts) | `client` methods |
| `AdsLib.h` | C port-lifecycle API (`AdsPortOpenEx` etc.) | IN (concepts) | `client` port ops (C2) |
| `AmsConnection.cpp` | Request/response mux: invokeId queue per port, receiver thread, DEVICENOTE dispatch, timeout | IN ⭐ | `client` core (C1) + `router` route reader (R3) |
| `AmsNetId.cpp` | NetId constructors (IPv4 → `a.b.c.d.1.1`, string parse w/ silent-zero) | IN ⭐ | `ads/netid.go` (A1) |
| `AmsPort.cpp` | Port slot impl: open/close, notification registry | IN | `router/port.go` (R2) |
| `AmsRouter.cpp` | Port allocation (first-free 30000+), route cache w/ refcounts, `AdsRequest` dispatch, connection-attempt guard | IN ⭐ | `router` core (R1–R5) |
| `AmsSocket.cpp` | AMS framing on socket: Write prepends `AmsTcpHeader`; ReadHeader skips malformed frames | IN ⭐ | `ads/frame.go` (A6) |
| `NotificationDispatcher.cpp` | Dispatcher thread impl | DEFER | phase 2 |
| `TlsSocket.cpp` | OpenSSL TLS impl + connect-info exchange | DEFER | phase 2 TLS |

### 13.3 `AdsLib/TwinCAT/` — TwinCAT SDK DLL shims

| File | Purpose | Verdict |
|------|---------|---------|
| `AdsDef.h` | Compat shims for `TcAdsDef.h` (Windows DLL ABI types) | OUT |
| `AdsLib.h` | Includes TwinCAT `<TcAdsAPI.h>` | OUT |
| `AdsLib.cpp` | ABI wrappers casting `long`→`ads_i32` for `TcAdsAPI` exports | OUT |

### 13.4 `AdsLib/bhf/` — utilities

| File | Purpose | Verdict |
|------|---------|---------|
| `ParameterList.h/.cpp` | CLI option parser (`key=value`, flags) | OUT — Go `flag` stdlib |
| `StringToInteger.h` | `try_stoi` template helper | OUT — `strconv` |
| `WindowsQuirks.h` | `_setmode(O_BINARY)` no-ops | OUT — Windows-only |
| `wrap_filesystem.h` | Warn if file world-accessible | OUT — logger-dependent |

### 13.5 Peripheral access modules (all sit above `AdsDevice`)

| File | Purpose | Verdict |
|------|---------|---------|
| `ECatAccess.h/.cpp` | EtherCAT master/slave enumeration (IO group 0x5000, master port 0xffff) | OUT |
| `MasterDcStatAccess.h/.cpp` | EtherCAT DC deviation statistics | OUT |
| `LicenseAccess.h/.cpp` | TwinCAT license info (port 30) | OUT |
| `RTimeAccess.h/.cpp` | Real-time CPU settings/latency (port 200, sys-serv port 10000) | OUT |
| `RegistryAccess.h/.cpp` | Registry read/write/import/export (.reg format, port 10000) | OUT |
| `SysServAccess.h/.cpp` | RECONFIG trigger + poll (port 10000) | DONE 2026-12-23 — server serves group 240 + RECONFIG (server/sysserv.go), verified with `adstool sysserv reconfig` |
| `AdsFile.h/.cpp` | File open/read/write/delete/rename/find (system service) | OUT — note Find's cursor protocol for later |
| `RouterAccess.h/.cpp` | Router queries (PCI scan etc.) | OUT |

Cross-cutting pattern (worth keeping in the design doc): every module holds an
`AdsDevice` and issues `ReadReqEx2`/`WriteReqEx`/`ReadWriteReqEx2` with strict
length validation; enumeration uses offset-increment until
`ADSERR_DEVICE_NOTFOUND`; one connection can address different AMS ports
(RTime writes port 10000 via the same NetId). Our client API should make
exact-length read/write first-class.

### 13.6 Tests, examples, tools, build

| File | Purpose | Verdict |
|------|---------|---------|
| `AdsLibUnitTest/main.cpp` | Server-free unit tests (fructose): frame/ringbuffer/symbol/notification/connection primitives | IN — blueprint for Go unit tests |
| `AdsLibTest/main.cpp` | Integration tests against a real ADS server (TestFrame, large-buffer read, etc.) | IN — integration test plan reference |
| `AdsLibTestRef/main.cpp` | TcAdsDll reference-behavior tests | DEFER — consult when spec ambiguous |
| `AdsLibOOITest/main.cpp` | OOI notification tests (error paths) | DEFER |
| `AdsTest/main.cpp`, `RegistryAccessTest.*` | Registry test harness | DEFER — harness pattern only |
| `AdsTool/main.cpp` | `adstool` CLI: read/write/state/raw/var, `--gw`, `--retry`, `--compare`, TLS flags | IN — CLI blueprint for `cmd/` |
| `example/example.cpp` | Canonical client flow (route → port → read `MAIN.byByte[4]` → notify) | IN — happy-path demo/test |
| `tools/fructose/*` | C++ test framework | OUT — Go `testing` |
| `meson.build`, `example/meson.build` | Build system; module inventory (standalone vs TwinCAT variants) | OUT — but confirms package split |
| `Dockerfile.build` | CI image (cross toolchains, qemu) | OUT — Go cross-compiles natively |
| `README.md` | Build + AMS route authorization docs | context — route model explains `GLOBALERR_MISSING_ROUTE` |
| `doc/source/conf.py` | Sphinx config | OUT |

### 13.7 Key facts extracted for the design

1. **NetId:** 6 bytes; IPv4 ctor → `a.b.c.d.1.1` (MSB first); string parse
   requires exactly 6 dot-separated components, `atoi`+`%256` each, silent
   zero-reset on malformed; format unpadded decimal; truthy = not all-zero.
2. **Ports:** pool of 128 (30000–30127), first-free allocation under lock,
   0/exhaustion on full; port 0 invalid everywhere; default timeout 5000 ms.
3. **Transport:** TCP :48898 (plain), :8016 (TLS, phase 2); connect timeout
   shared across all resolved addresses; everything little-endian.
4. **One outstanding request per port** per connection (C++ `queue[128]` CAS)
   — matches our sync-client constraint.
5. **Route authorization model** (README): clients must be routed/authorized
   on the target before ADS works — explains `GLOBALERR_MISSING_ROUTE` (0x0007).
6. **Error codes:** full verified table in `ads/roadmap.md` A4 and §10.6.

---

## 14. Test-plan blueprint (from the C++ test suites)

The C++ repo ships four test programs; two are direct blueprints.

### 14.1 Unit tests — from `AdsLibUnitTest/main.cpp` (52 cases, server-free)

These map ~1:1 onto Go unit tests (all loopback/fake-peer based, no real PLC
needed). Grouped by target Go package:

**`ads/` package:**
- `TestSymbolEntry` (14 cases) → `ads/symbol.go` parser boundary tests:
  all-empty strings; buffer shorter than header; comment/name/type length
  larger than buffer or overflowing (0xFFFF); entryLength larger than buffer /
  UINT32_MAX / too short; name-only / type-only / comment-only entries.
  Every malformed case must return an error (Go) vs throw (C++).
- `TestFrame` (2 cases) → frame codec: pop beyond end bounded by capacity;
  pop larger than remaining.
- `TestAmsAddr` (1) → `Addr` ordering semantics.
- `TestIpV4` (1) → IPv4→NetId conversion + invalid input rejection
  (too short, octet 257, negative, non-numeric). Go version returns errors
  instead of throwing — same cases, `errors.Is` assertions.

**`client/` + `router/` (transport):**
- `TestTcpSocket` (5) → dial semantics: connect ok; connect-refused fails
  *immediately*; connect-timeout (full backlog) returns `ErrSyncTimeout`;
  write-after-peer-closed returns error without crashing (Go: no SIGPIPE by
  default). The "refused must be fast (<5s, not the full timeout)" property
  is worth keeping in Go tests.
- `TestAmsConnection` (3) → request mux: peer-closed fails requests *fast*
  (≈half the sync timeout, not the full one) and subsequent requests also
  fail fast; graceful close waits for peer; close gives up on silent peer.
- `TestAmsSocket` (1) → `ReadHeader` must **skip malformed frames** (too
  short, wrong length) and find the next good frame. Our Go frame reader
  should do the same (resync), or at least document why not.
- `TestAmsResponse` (1) → released slot must clear invokeId (no stale
  matches). Relevant to the router's pending-request table.

**Phase 2 (notifications):** `TestNotificationDispatcher` (6) — malformed
streams (truncated, huge numStamps/numSamples/sampleSize) are skipped, good
stream still delivered, throwing callback doesn't kill the dispatcher.
`TestRingBuffer` (2) — byte-level ring semantics.

**Phase 2 (TLS):** `TestTls` (16) — connect-info encode/decode byte layout,
limits (hostname 1023, user/pwd 255), fingerprint parsing, mode validation,
handshake timeout, plain/secure parallelism, secure-never-reuses-plain,
reuse-requires-same-settings. The **`FakeTarget` pattern** (an independent
wire-format parser acting as a fake AMS peer) is the right design for Go
fakes across the board.

### 14.2 Integration tests — from `AdsLibTest/main.cpp` (real target)

Behavioral contract to replicate against our own router+server pair:

| C++ test | Go equivalent |
|----------|---------------|
| `testAdsPortOpenEx` (open NUM_PORTS_MAX, next fails, double-close → PORTNOTOPEN) | router port pool exhaustion + client close semantics |
| `testAdsReadReqEx2` (read 0x4020/0 uint32) | client READ by index group |
| `testAdsReadReqEx2LargeBuffer` (symbol handles, AMS fragmentation) | client READ by symbol name; **fragmentation test** (payload > MTU) |
| `testAdsReadDeviceInfoReqEx` | client DeviceInfo vs server name/version |
| `testAdsReadStateReqEx` (+ bogus port → GLOBALERR_TARGET_PORT 0x0006) | client State + error propagation |
| `testAdsReadWriteReqEx2` | client ReadWrite + server atomic read+write |
| `testAdsWriteReqEx` (+ readback) | client Write |
| `testAdsWriteControlReqEx` (STOP→verify→RUN→verify) | client SetState vs server state |
| `testAdsNotification` (1024/port, bad delete → REMOVEHASH) | phase 2 |
| `testAdsTimeout` (default 5000 ms) | client timeout get/set |
| `testAmsRouterAddRoute/DelRoute/SetLocalAddress` | router AddRoute/DelRoute (milestone 3) |

The fragmentation case (`LargeBuffer`) matters most for Go: C++ `Frame` is a
growable buffer; Go must handle multi-segment TCP reads (`io.ReadFull` on
the declared length, not one `Read` per frame).

### 14.3 CLI grammar — from `AdsTool/main.cpp` (blueprint for `cmd/adsclient`)

Full grammar: `adstool [<target[:port]>] [OPTIONS...] <command> ...`
(`--help` → stdout/0, errors → stderr/1). Options worth copying:
`--gw=<host>` (mandatory), `--localams=<netid>`, `--connect-timeout=<ms>`
(default 20000), `--retry=<n>` (re-runs whole command).

Commands to port now (plain-ADS subset):
- `state [--compare] [<value>...]` — no value: print current state; value:
  request it; `--compare`: write nothing, exit 0 iff current ∈ values.
  (The `--retry=60 state --compare 5 15` idiom = poll until RUN.)
- `var [--type=<T>] <name> [<value>]` — read or write a symbol.
- `raw [--read=<n>] <IGrp> <IOffs>` — stdin empty + `--read` → read;
  stdin only → write; both → readwrite. Hex group/offset accepted.
- `plc read-symbol` / `plc write-symbol` / `plc show-symbols`.

Deferred (TwinCAT-specific services): `ecat`, `dc-diag`, `license`,
`registry`, `rtime`, `pciscan`, `sysserv`, `startprocess`, `file`,
`addroute`, `fingerprint`, `netid`.

### 14.4 Happy-path demo — from `example/example.cpp`

The Go demo (`cmd/adsclient` or an example test) should walk the same flow:
connect to router → open port → read symbol by index (0x4020) → read/write
symbol by name (`MAIN.byByte[0]`) → array read/write → print state.
Notifications (steps 4–5 in the C++ example) are phase 2.
---

## 15. Detailed Analysis: Remaining Symbol Groups (S3 Parity)

To reach full functional parity with the specified range 0xF003–0xF00C, the server must handle the following previously unused groups:

### 15.1 `IGrpSymInfoByName` (0xF007)
- **Purpose**: Returns basic symbol metadata without the full entry header and strings.
- **Wire Format (Response)**: A simple pair of `uint32` values: `[DataType, Size]`.
- **Server Implementation**: Extract `DataType` and `size` (from `typeSize`) from the `Symbol` struct and return as a 8-byte buffer.

### 15.2 `IGrpSymVersion` (0xF008)
- **Purpose**: Returns the version/revision of a specific symbol.
- **Wire Format (Response)**: A single `uint32` representing the symbol version.
- **Server Implementation**: Return a constant `1` (v1) or add a `Version` field to the `Symbol` struct to support symbol updates without handle invalidation.

### 15.3 `IGrpSymDownload` (0xF00A)
- **Purpose**: Allows a client to provide symbol definitions to the server (e.g. from an external .sym file).
- **Wire Format (Request)**: A `Write` operation containing a blob of `AdsSymbolEntry` structures, identical in format to the `SYM_UPLOAD` (0xF00B) blob.
- **Server Implementation**: Parse the incoming blob; for each entry, call `SymbolTable.Add` (or a new `Update` method) to register the symbol.

---

## 16. Symbol Attributes & RPC Support (Advanced)

Implements the ability to mark symbols with attributes (e.g. `TcRpcEnable`) and
invoke RPC methods on the server.

### 16.1 Attribute Mechanism
- **Discovery**: RPC-enabled symbols (typically Function Block instances) are identified in the symbol table via the `ADSSYMBOLFLAG_TCCOMIFACEPTR` flag (bit 4) in the `AdsSymbolEntry.flags` field. Similarly, type definitions (uploaded via `0xF00E`) can carry attributes that define the structure's RPC capabilities.
- **Storage**: The server's `Symbol` struct should be extended to include an `Attributes` bitmask or a map of attribute names to values.

### 16.2 RPC Invocation (`InvokeRpcMethod`)
Based on the .NET API and TwinCAT specifications, RPC is not a simple memory read/write but a method call on a PLC object.
- **Address**: The request targets a symbol path (e.g. `MAIN.fbTest`) and a specific method name (e.g. `Method1`).
- **Wire Format**: RPC calls likely utilize a specialized ADS command or a dedicated Index Group (outside the standard `0xF...` range). The payload contains:
    1. Method name (NUL-terminated string).
    2. Input parameters (serialized as a sequence of values).
    3. Return value specification.
- **Execution Flow**:
    `Client` $\rightarrow$ `S-RPC Command` $\rightarrow$ `Server` $\rightarrow$ `Find Symbol (FB instance)` $\rightarrow$ `Verify RPC Flag` $\rightarrow$ `Lookup Method` $\rightarrow$ `Execute` $\rightarrow$ `Return Result`.

### 16.3 Implementation Plan
1. **Attribute Storage**: Extend `Symbol` struct to store attributes.
2. **Wire Format**: Ensure `UploadBlob` includes the `TCCOMIFACEPTR` flag for RPC-enabled symbols.
3. **RPC Execution**: Implement a handler for the RPC command/index group.
4. **Parameter Mapping**: Implement encoding/decoding of method parameters based on the symbol's type information.

Tests: `server/rpc_test.go` — mock RPC method, call via client, verify return
value and output parameters.

**Resolved 2026-12-23** (ads/rpc.go, server/rpc.go, client/rpc.go): the call
rides CmdReadWrite on index group `0xF00D` (IGrpRpcCall — inside the `0xF`
range after all, the only single-round-trip command that carries both
arguments and results); a method-info query on `0xF00E`
(IGrpRpcMethodInfo, CmdRead) returns the parameter declarations
`{retDataType, retSize, inCount, (dataType, size)…}` so the client can encode
arguments without a priori type knowledge (the counterpart of browsing
`IRpcMethod.Parameters`). Wire: write data = NUL-terminated symbol path +
method name + u32 argument count + per argument (u32 length, bytes); read
data = u32 return length + return bytes + u32 OUT count + per OUT (u32
length, bytes); values use the shared `ads.RpcEncodeParam`/`RpcDecodeParam`
codec (fixed types via EncodeValue, STRING/WSTRING via the PLC buffer
codecs, BIGTYPE the raw image). The execution flow matches the sketch
(Find Symbol → Lookup Method → Execute → Return Result); the TCCOMIFACEPTR
flag check is not enforced (the server's method registry is authoritative).

---

## 17. Porting Status & Gap Analysis (Finalized 2026-12-22)

This section summarizes the actual state of the Go port relative to the C++ reference and the interop goals.

### Implementation Checklist
- [x] **`ads/` (Wire Protocol)**: NetId, Addr, Header, and Frame codecs fully implemented. Symbol entry parsing and encoding match the C++ reference. Verified by unit tests.
- [x] **`router/` (Router Service)**: Port registry, route table, and frame dispatch (local and remote) implemented. Supports the "one router per PC" model. Verified by integration tests.
- [x] **`server/` (ADS Server)**: Implements the request-side of all core commands: `READ`, `WRITE`, `READWRITE`, `READSTATE`, `WRITECONTROL`, and `READDEVICEINFO`. Symbol table upload (`SYM_UPLOAD`) is fully functional. Verified by C++ harness.
- [x] **Notifications (Phase 2)**: `ADD`, `DEL`, and `Push` (0x08) implemented for both `SERVERCYCLE` and `SERVERONCHA` modes. Includes lazy cycle tickers and `connW` serialization. Verified by C++ harness.

### Deviations & Design Decisions
- **Notification Scope**: The server only serves handle-based notifications (`IGrpSymValByHnd` 0xF005). Since AdsLib resolves name-based requests to handles client-side before sending the ADD request, this is transparent to the client.
- **Watch-Size Policy**: The server rejects `ADD` requests where `cbLength` is smaller than the symbol size (`ErrInvalidWatchSize` 0x0717). It always pushes the full symbol value to avoid truncated data.
- **Router Push Routing**: To support the AdsLib "one port per connection" model, the router tracks the `claimedPort` of the last `ADD` request per connection and restores it during `deliverPush`.
- **Handle Stability**: Handles are simple 1-based indices into the symbol table and are not recycled in v1.

### Remaining Gaps
- **Rich Data Types**: fixed-size numeric types (INT, DINT, REAL, etc.), BOOL, `STRING`/`WSTRING` (variable-size, NUL-padded wire format, 2026-12-22 commit 94615b4) and — since 2026-12-22 — `BIGTYPE` (structs/arrays/user-defined types: the value is a raw little-endian memory image of any length, moved as-is by READ/WRITE/READ_WRITE; wire parity verified with the C++ AdsLib harness) are all supported. Flattened `name.field` symbols work via per-field AddSymbol. Since 2026-12-23 fixed-size arrays additionally have a typed whole-array API (`ads.EncodeArrayValue`/`DecodeArrayValue`, `Server.AddArraySymbol`, client `ReadArray`/`WriteArray` over the BIGTYPE image); arrays of variable-size elements (STRING/WSTRING/BIGTYPE) are future work. Structs follow the same model (2026-12-23): a struct is one BIGTYPE symbol whose image is the packed little-endian concatenation of its field encodings (no alignment padding — a server-defined convention, since the symbol table carries no type definition), with a declared field layout (`ads.StructField{Name, DataType, Size}`, `ads.EncodeStructValue`/`DecodeStructValue`, `Server.AddStructSymbol`, client `ReadStruct`/`WriteStruct`); nested-composite (BIGTYPE) fields are rejected, member access stays available via flattened `name.field` symbols. No known gaps remain here.
- **Write-by-Name**: `IGrpSymValByName` (0xF004) is served for reads and, since 2026-12-22, for writes too — the write data carries the NUL-terminated symbol name followed by the value bytes (a server-defined convention; the reference clients write via handles, and the typed Go client's `WriteByName` keeps that grounded flow). Roadmap item closed.
- **Unused Groups**: Groups `0xF007` (INFOBYNAME), `0xF008` (VERSION), and `0xF00A` (DOWNLOAD) are unused by AdsLib, but the Go server serves them for full 0xF003–0xF00C parity (roadmap M5, 2026-12-22): 0xF007 answers `{DataType u32, Size u32}`, 0xF008 a single `u32` version (1), and 0xF00A registers symbols from an upload-format entry blob under CMD_WRITE.
- **RPC**: symbol attributes & `InvokeRpcMethod` — **implemented 2026-12-23** as a server-defined convention (§16): `IGrpRpcCall` (0xF00D, CmdReadWrite — arguments in the write data, return value + OUT parameters in the read data) and `IGrpRpcMethodInfo` (0xF00E, CmdRead — parameter declarations for client-side argument encoding); server `RegisterRpcMethod` registry (the method's symbol must exist in the table) + client `InvokeRpcMethod` with a cached declaration. TCCOMIFACEPTR flag enforcement left as future work.
- **Secure ADS**: TLS support is deferred.

### Final Conclusion
The Go port is **functionally complete** with respect to the AdsLib client's requirements. All operations exercised by the C++ integration harness — including atomic ReadWrite, state transitions, and both notification modes — are fully supported and verified. Milestones 4–6 (client API validation, symbol parity 0xF003–0xF00C, CLI polish) and client-side device notifications are complete; RPC landed 2026-12-23 (§16), and Secure ADS (TLS) remains as held Phase 3 work.
