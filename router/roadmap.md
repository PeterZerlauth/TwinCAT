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
first version the port is just a (conn, handler) pair — notifications come in
phase 2.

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
- DEVICENOTE pushes (phase 2) → deliver to local port.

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
rejected. Routes from `RemoteConnections` seed the route table (R3) — the
dispatcher dials `Address:48898` on first use for that NetId.

CLI (in `cmd/adsrouter`): just `--config <file>`. No `--netid`/`--route`
flags — everything comes from the config file.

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

The following item was identified during review and has been addressed:

- [x] **H3: Pending Table Reaper** (Priority: Low)
  - Lost responses in long-lived connections leak memory in `r.pending`.
  - Implemented a background ticker in `router.go` to prune expired pending requests every 10s.
