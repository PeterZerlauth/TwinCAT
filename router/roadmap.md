# `router/` — AMS router service (detailed roadmap)

The central service, **one per PC**. Listens on TCP :48898, owns the AMS port
namespace (30000–30127), keeps a route table of remote NetIds, and dispatches
frames to a local port or forwards them to a remote router.

This is the part with **no C++ server-side reference** — the C++ `AmsRouter`
is a client-side emulation only. The wire semantics come from
`AmsRouter.cpp`/`AmsConnection.cpp`; the accepting/serving behaviour is net-new.

Design rules: flat, one goroutine per connection (reader), mutex-guarded
shared state, no closures. Stdlib only (`net`, `sync`, `time`, `errors`).

---

## R1. `router.go` — Router core

C++ source: `AmsRouter.h`, `standalone/AmsRouter.cpp`, `Router.h`.

```go
type Router struct {
    netId    ads.NetId            // this router's NetId
    listenAddr string             // ":48898"

    mu     sync.Mutex
    ports  map[uint16]*portEntry  // registered local AMS ports (30000..30127)
    routes map[ads.NetId]*route   // remote NetId → connection

    ln      net.Listener
    closing chan struct{}
}

func NewRouter(netId ads.NetId, listenAddr string) *Router
func (r *Router) ListenAndServe() error  // accept loop
func (r *Router) Close() error
```

Port allocation (from `AmsRouter::OpenPort`): scan `30000..30127` for first
free slot; return error when full (`ADSERR_CLIENT_PORTBUSY`-equivalent).

## R2. `port.go` — port registry

```go
type portEntry struct {
    netId   ads.NetId      // owner's NetId (usually the router's)
    kind    portKind       // kindClient | kindServer
    conn    net.Conn       // inbound connection this port is served on
    handler FrameHandler   // server-side handler (nil for clients)
}
type portKind int
const ( kindClient portKind = iota; kindServer )

type FrameHandler interface {
    HandleFrame(src ads.Addr, hdr ads.Header, payload []byte) (ads.Header, []byte, error)
}

func (r *Router) allocatePort() (uint16, error)
func (r *Router) releasePort(port uint16)
func (r *Router) registerPort(port uint16, h FrameHandler) error
```
`AmsPort.cpp` semantics: a port owns a timeout + notification list; in our
first version the port is just a (conn, handler) pair — device-notification
pushes are forwarded in phase 2 (R9).

## R3. `route.go` — routes to remote routers

C++ source: `AmsRouter::AddRoute/DelLocalRoute`, `AmsConnection` (dial +
receiver).

```go
type route struct {
    netId   ads.NetId      // remote NetId
    conn    net.Conn       // TCP conn to remote :48898
    refs    int            // refcount (C++ mapping semantics)
    pending chan struct{}  // guards against double-dial (C++ m_ConnectionAttempt)
}

func (r *Router) AddRoute(netId ads.NetId, gateway string) error
//   1. lock; if route exists → refs++, return
//   2. mark pending; dial gateway:48898 (timeout); spawn route.readLoop()
//   3. store; refs=1
func (r *Router) DelRoute(netId ads.NetId) error  // refs--; last user closes conn
```

`route.readLoop()` = server-side twin of `AmsConnection`'s receiver:
- `ads.DecodeFrame` from the remote conn;
- response frames (StateFlags=Response) → match by `InvokeId` + target port →
  deliver to the local client conn that sent the original request;
- DEVICENOTE pushes (cmdId 0x08, phase 2) → deliver to the local client port
  (R9), classified before the response check.

## R4. `listener.go` — inbound connections

```go
func (r *Router) acceptLoop()   // ln.Accept → go r.serveConn(conn)
func (r *Router) serveConn(c net.Conn)
//   1. ads.DecodeFrame loop (one reader goroutine per conn)
//   2. determine direction:
//      - frame from a CLIENT conn (target = own netId, port registered)
//        → local dispatch (R5)
//      - frame from a REMOTE ROUTER conn
//        → response/push delivery (R3 readLoop handles this)
//   3. on conn close: release ports/routes owned by it
```
Connection identity: the router must know, per inbound TCP conn, whether it
carries client traffic or router-to-router traffic. First version: a simple
handshake — remote routers announce themselves (e.g. first frame with a
dedicated cmdId, or a one-line greeting); clients are everything else.
**Decision point** — see R6.

## R5. `dispatch.go` — frame routing

C++ source: `AmsRouter::AdsRequest` (outbound side), inverted for inbound.

```go
func (r *Router) dispatch(src ads.Addr, hdr ads.Header, payload []byte)
//   case 1: hdr.TargetPort is a registered LOCAL port
//           → handler.HandleFrame(src, hdr, payload); write response back
//             to the conn (Source stamped with the port's addr)
//   case 2: hdr.TargetNetId == r.netId but port unknown
//           → error response (invalid port)
//   case 3: hdr.TargetNetId is remote
//           → route lookup (AddRoute if needed); stamp Source = local addr
//             of the requesting port; write frame to route conn
```
Response path (from remote): `route.readLoop` receives a frame whose
`InvokeId` matches an outstanding local request → find the local client conn
by (targetPort, invokeId) → write back.

Request/response table:
```go
type pendingReq struct {
    conn    net.Conn      // local client conn to answer
    port    uint16
    timeout time.Time
}
// keyed by (route.netId, invokeId) — one outstanding per port, like C++
```

## R6. `register.go` — port registration control plane (DECIDED: static port)

**Decision (2026-12-21): statically declared port.** Server AMS ports are
declared statically by the server (e.g. a PLC-style server uses port 851);
they are never allocated dynamically or inferred from traffic. Client ports
(30000–30127) are router-allocated on request (see C2).

**Amendment (2026-12-22): port 0 = client registration.** A register
request with `Port == 0` no longer fails with `ErrClientInvalidParam`; it
registers the conn as a *client*: the conn keeps the pool port `serveConn`
allocated for it at accept, and one is allocated if missing (same
`ensureClientPort` helper `CmdOpenPort` uses), reply `{result: 0}`.
Non-zero ports keep the server-binding path below. (`cmd/adsserver` also
lost its config file the same day — its port comes from the `-port` flag;
the router itself stays config-driven, R7.)

Binding mechanism on connect (the port *value* comes from config; the frame
just binds it to the live connection):
- Private cmdId in `ads` (e.g. `CmdRegisterPort`): payload =
  `{netId NetId, port uint16}`; router checks the port is free and not in
  the client pool, binds it to this conn, replies `{result uint32}`.
- Router replies `ROUTERERR_PORTALREADYINUSE` (0x0506) if taken, or an
  error if the port is outside the allowed server range.
- On conn close the router releases the binding.

The client side of the control plane (`CmdOpenPort`): client sends a request,
router assigns first-free port in 30000–30127 (C++ `OpenPort` scan), replies
`{result uint32, port uint16}`. Exhaustion → `ROUTERERR_NOMOREQUEUES`
(0x0508) equivalent.

## R7. `config.go` — startup configuration (DECIDED: JSON file)

Router config is a JSON file (loaded via `--config <file>`, default
`config.json`) — see the format in the root `roadmap.md`:

```go
type RouterConfig struct {
    AmsRouter struct {
        Name              string          `json:"Name"`
        NetId             string          `json:"NetId"`   // strict-parsed
        TcpPort           int             `json:"TcpPort"` // default 48898
        RemoteConnections []RemoteConn    `json:"RemoteConnections"`
    } `json:"AmsRouter"`
}

type RemoteConn struct {
    Name    string `json:"Name"`    // label
    Address string `json:"Address"` // hostname (DNS) or IPv4 dotted-decimal
    NetId   string `json:"NetId"`   // remote AMS NetId
    Type    string `json:"Type"`    // "TCP_IP" only, for now
}
```

Validation at startup: NetId parses strictly (error otherwise); `Type` must be
`"TCP_IP"`; `TcpPort` default 48898; duplicate NetIds in RemoteConnections
rejected. Routes from `RemoteConnections`
seed the route table (R3) — the dispatcher dials `Address:48898` on first use
for that NetId.

CLI (in `cmd/adsrouter`): just `--config <file>`. No `--netid`/`--route`
flags — everything comes from the config file.

## R8. Simpler construction & start API (implemented 2026-12-22)

**Request (2026-12-22, inline notes in router.go):** simpler usage —
`router.NewRouter(name, port)` + `Start()` instead of the current
NetId-and-address constructor plus `ListenAndServe`/`Addr`/`Close`.

Current vs proposed:
```go
// current (explicit identity + address, blocking serve):
r := router.NewRouter(netId, "127.0.0.1:48898") // caller parses the NetId
go r.ListenAndServe()
addr := r.Addr()
r.Close()

// proposed (name + TCP port; identity derived):
r := router.NewRouter("MyRouter", 48898)
if err := r.Start(); err != nil { ... } // binds synchronously, serves in background
addr := r.Address()
r.Stop()
```

Grounding:
- **NetId is optional in C++.** `AmsRouter(AmsNetId netId = AmsNetId{})`
  (AmsRouter.h:13); when unset it is *derived from the local IP* —
  "in case no local AmsNetId was set previously, we derive one",
  `localAddr = AmsNetId{conn->ownIp}` (AmsRouter.cpp:102-105).
- **Derivation formula:** `AmsNetId(ipv4)` = the four IP bytes followed by
  `.1.1` (AmsNetId.cpp:10-18) — the TwinCAT convention; e.g.
  192.168.100.10 → "192.168.100.10.1.1" (the NetId the test suite uses).
- **Start/Stop shape** matches the inline notes and `net/http`'s
  `Server.Serve`/`Shutdown` (serve in background, separate stop handle);
  Go's own `ListenAndServe` blocks, hence the semantics decision below.

Decisions (all taken as recorded below, 2026-12-22):
1. **Constructors.** `NewRouter(name string, port int) *Router` becomes the
   simple entry point: name is the log label only (the router config's
   `AmsRouter.Name`), the NetId derives from the first non-loopback IPv4
   + `.1.1`. The explicit form is kept under a new name for the
   config-driven `cmd/adsrouter` (NetId comes from the file) and for
   tests: `NewRouterWithNetId(netId ads.NetId, listenAddr string)
   *Router`. Derivation failure (no suitable IPv4) must surface as an
   error from Start — never a silent zero NetId.
2. **Start semantics.** The sketch `err := r.Start(); if err == nil` implies
   *non-blocking*: bind synchronously (bind errors surface at the call
   site) and run the accept loop in an internal goroutine — the router
   already runs one goroutine per connection, so this fits the concurrency
   model. `Stop() error` shuts down; a `Wait()`/done channel joins.
   Alternative: also keep a blocking `Run() error` for the main-goroutine
   case (`cmd/adsrouter` currently does `return r.ListenAndServe()` after
   wiring its signal handler).
3. **Renames** (inline notes): `ListenAndServe` folded into Start/Run,
   `Addr` → `Address`, `Close` → `Stop`. Mechanical, ~8 files (test
   harnesses + cmd/adsrouter); `net.Listener.Addr()` and `conn.Close()`
   stay untouched.
4. **The "router is a client" note is not actionable** (investigated
   2026-12-22): the router is a TCP *server* on 48898 that clients and
   servers both dial — C++ `AmsRouter.cpp` binds/accepts and never dials a
   local server, and the integration test's C++ client dials the Go
   router. The C++ `AmsRouter` class is a *client-side* routing emulation
   (top-of-file note), the likely source of the confusion. No behaviour
   change — renames only.

Migration:
- `cmd/adsrouter`: config NetId → `NewRouterWithNetId`; signal handler
  calls `Stop`; main blocks on `Run`/`Wait`.
- Tests: `NewRouter(name, 0)` for a random port + `Address()` to read it
  back; `t.Cleanup` calls `Stop`.

Implementation (2026-12-22): all four decisions taken as proposed —
- `NewRouter(name string, port int)` (simple entry point, NetId derived at
  Start) and `NewRouterWithNetId(netId, listenAddr)` (config/tests);
  derivation lives in `router/netid.go` (`deriveNetId`, first non-loopback
  IPv4 + `.1.1`), failure is a Start error.
- `Start() error` binds synchronously and serves in a background goroutine;
  `Run() error` is the blocking twin (`cmd/adsrouter` uses it); `Wait()`
  joins via the done channel; `Stop() error` is terminal.
- Renames complete: `ListenAndServe` gone, `Addr` → `Address`, `Close` →
  `Stop`; `Name()` exposes the log label. Because `Start` binds before it
  returns, the test harnesses dropped their listener-polling loops.
- The "router is a client" note: investigated, not actionable (see
  decision 4) — renames only, no behaviour change.

Follow-up (2026-12-22, Task.md "review the comments"): `NewRouter` becomes
the config-driven constructor — `NewRouter(configPath string) (*Router,
error)` loads the JSON config (identity + routes) internally; the old
`NewRouter(name, port)` entry point (which had no callers) is gone, and
`NewRouterWithNetId` stays for test fixtures. `RouterConfig.SeedRoutes` is
renamed to `LoadRoutes`. New accessors `ListenAddr()` and `RouteCount()`
keep cmd/adsrouter's startup log line. "Press any key to stop" is
implemented as a Ctrl+C hint plus the existing signal-based shutdown — a
stdin key-read would break service contexts where stdin is not a terminal.

---

## R9. Device notification push forwarding (phase 2 — implemented 2026-12-22)

A server pushes device-notification values (CmdDevNote 0x08) addressed to the
client that registered them (`server/roadmap.md` S8 has the full wire
contract). The router must return each push to the right client conn and
restore the client's claimed pool port. Grounded in the client side —
`AmsConnection::ReceiveNotification` and `NotificationDispatcher::Run`.

- **Classification before state flags**: `handleFrame` classifies cmdId 0x08
  as a push *before* the `StateFlagResponse` check — a push is a
  server-initiated frame, never a response, so it must not be matched against
  the pending-response table (the C++ client does the same cmdId-first split,
  AmsConnection.cpp:426-429). Pushes go to `deliverPush`.
- **Claimed port**: each client conn records the pool port it claimed
  (`amsConn.claimedPort`), stamped by `recordPushPort` on all three dispatch
  paths (`dispatchLocalForwarded`, `dispatchRemote`, and
  `dispatchLocalInProcess` — the last added for uniformity). A push's
  TargetPort is the *router-internal* port of the client conn (the ADD
  request's source addr); `deliverPush` restores it to the claimed pool port
  so the client's dispatcher — keyed by `{TargetPort, SourceNetId+SourcePort}`
  (AmsConnection.cpp:356-357) — finds its ring.
- **Drop semantics**: `deliverPush` silently drops a push whose target port is
  unknown or belongs to a server port (not a client). A client conn with no
  claimed port gets the internal port unchanged (defensive).
- Tests: `router/dispatch_test.go` — `TestDeliverPushRestoresClientPort`
  (ADD → push flow, port restoration, a StateFlagResponse push still
  delivered as a push, the pending ADD entry survives pushes) and
  `TestDeliverPushDropsNonClientTarget` (unknown port and server port
  dropped; unclaimed client conn keeps the internal port).

---

## Concurrency model
| Thing | Goroutines |
|-------|-----------|
| listener | 1 accept loop |
| each inbound conn | 1 reader |
| each route | 1 reader (`route.readLoop`) |
| shared state | `Router.mu` (ports, routes, pending) |

No lock held across network I/O. Frame writes to a conn guarded by a per-conn
mutex (or rely on single writer per conn).

## Tests
1. Unit: port allocation (exhaustion, release/reuse).
2. Unit: dispatch case 1/2/3 with fake conns (`net.Pipe`).
3. Integration: client → router → in-process server handler; response returns.
4. Integration (milestone 3): two router processes, cross-machine read.

## Hardening & Stability (Post-Implementation)

The following items were identified during review:

- [x] **H3: Pending Table Reaper** (Priority: Low)
  - Lost responses in long-lived connections leak memory in `r.pending`.
  - Implemented a background ticker in `router.go` to prune expired pending requests every 10s.

- [x] **H4: Notification Injection Guard** (Priority: Medium)
  - deliverPush (R9) currently accepts 0x08 frames from any connection.
  - An attacker could inject fake notifications by guessing a client's port and handle.
  - Implemented: `deliverPush` now validates the source conn role and the target
    NetId. Only server conns (own a registered `kindServer` port — see
    `Router.ownsServerPort`; a server conn's `amsConn.port` is still its
    pool port, so the port table is the identity) and route conns (`port == 0`)
    may push; local client conns are dropped. Pushes addressed to a NetId other
    than this router's are also dropped. Tests: `TestDeliverPushRejectsClientSource`,
    `TestDeliverPushRejectsForeignNetId`.
  - Note: the initial guard keyed on `src.port`'s kind, which wrongly dropped
    every server push (a server conn's `conn.port` is its pool port); fixed by
    checking `ownsServerPort`. Caught by the C++ integration harness.

- [x] **H5: Bounded Route Establishment** (Priority: Medium)
  - `exchangeTlsConnectInfo` read the server's connect-info response with no
    deadline: a peer that completes the TLS handshake but stalls there left
    `dialing` set forever — the route wedged (later requests waited ~30 s,
    then got `ErrMissingRoute`) and the dial goroutine leaked.
  - The 10 s dial bound was also a single package constant, while AdsLib
    clients give up on a request after ~5 s (`AmsPort.h` `DEFAULT_TIMEOUT =
    5000`), so a hung dial always lost the race: the client saw its own
    `0x745` instead of the router's precise error code.
  - Implemented: `dialTLS` sets a deadline around the connect-info exchange
    (cleared on success, so AMS traffic stays unbounded); routes carry a
    per-route bound, overridable via the config field `DialTimeoutMs`
    (default 10 s unchanged), covering TCP connect, TLS handshake, and the
    exchange. Beckhoff's own reference keeps connect (20 s) deliberately
    above request (5 s) timeout — the knob lets operators facing flaky
    endpoints drop below the client budget. Tests:
    `TestRouteDialTimeoutFastFail`, `TestRouteTLSDialBoundsExchange`,
    `TestLoadRoutesDialTimeout`.
  - Update (2026-12-29): the `DialTimeoutMs` knob and the per-route bound
    were removed the same day — an unofficial extension with no TwinCAT
    counterpart. The exchange deadline stays, bound by the fixed 10 s
    package constant (`dialTimeout`, now a var so the wedge test can
    shorten it). `TestRouteDialTimeoutFastFail`,
    `TestLoadRoutesDialTimeout`, and the negative-validation case went
    with the knob.
