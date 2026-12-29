# `router` — AMS router

One router per PC: it listens on TCP :48898, owns the AMS port namespace,
and routes frames between local servers, local clients, and other routers.

## Description

A real TwinCAT installation wires one router per PC; this package is that
router, in pure Go. Router↔router traffic can be tunnelled over TLS
(Secure ADS S1–S4), and the router is configured from a JSON file — or it
runs zero-config from sensible defaults when no file is present.

Design rationale and history live in [roadmap.md](roadmap.md); this file
documents the public API and the config format.

## Getting Started

### Dependencies

- Go 1.27+ — standard library only, no external dependencies, no CGO.
- Optional: a JSON config file (a missing file selects zero-config
  defaults — see *Executing program* below).

### Installing

```bash
go get github.com/PeterZerlauth/TwinCAT
```

Then `import "github.com/PeterZerlauth/TwinCAT/router"`, or run the
standalone service straight from a checkout: `go run ./cmd/adsrouter
-config config.json`.

### Executing program

```bash
cat > config.json <<'EOF'
{
  "AmsRouter": {
    "Name": "LocalSystem",
    "NetId": "169.168.0.1.1.1",
    "TcpPort": 48898
  }
}
EOF
go run ./cmd/adsrouter -config config.json
```

```go
r, err := router.NewRouter("config.json")
if err != nil {
    log.Fatal(err)
}
defer r.Stop()
r.Run() // blocks in the calling goroutine
```

`NetId` must be a six-dot-decimal AMS NetId derived from the machine's
address — never the loopback `127.0.0.1.1.1` (clients reach same-host
servers through that alias regardless). Malformed input is an error; there
is no silent-zero fallback.

**Zero-config:** a missing config file is not an error — `NewRouter` falls
back to defaults: `Name` = local hostname, `NetId` = the host's first
non-loopback IPv4 + `.1.1` (derived at `Start`; startup fails with a clear
error if no such address exists), `TcpPort` 48898, `TlsPort` 8016, Secure
ADS off. A sparse config works the same way: absent fields take defaults,
explicit values are kept.

## API

| Method | Description |
|---|---|
| `NewRouter(configPath string) (*Router, error)` | Load JSON config, build the router; a missing file selects zero-config defaults. |
| `NewRouterWithNetId(netId ads.NetId, listenAddr string) *Router` | Programmatic construction (tests, embedding). |
| `Run() error` | Start and block until `Stop`. |
| `Start() error` / `Wait()` | Async twin of `Run`. |
| `Stop() error` | Shut down listeners and connections. |
| `Address() string` / `ListenAddr() string` | Bound listen address. |
| `NetId() ads.NetId` / `Name() string` | Router identity. |
| `RouteCount() int` | Number of configured remote routes. |
| `AddRoute(netId ads.NetId, gateway string) error` | Add a remote route at runtime. |
| `AddRouteWithTLS(netId ads.NetId, gateway string, tlsConfig *TlsConfig) error` | Same with a Secure ADS route. |
| `DelRoute(netId ads.NetId) error` | Remove a route. |
| `LoadConfig(path string) (*RouterConfig, error)` / `ParseConfig(data []byte)` | Config loading helpers. |

## Config format

```jsonc
{
  "AmsRouter": {
    "Name": "LocalSystem",        // label
    "NetId": "169.168.0.1.1.1",   // this router's AMS identity
    "TcpPort": 48898,             // plain ADS listener
    "TlsPort": 8016,              // Secure ADS listener (default 8016)
    "Tls": { ... },               // inbound listener TLS identity (opt-in)
    "RemoteConnections": [        // other routers to tunnel to
      {
        "Name": "PLC2",
        "Address": "192.168.1.20",
        "NetId": "192.168.1.20.1.1",
        "Type": "TCP_IP",
        "Tls": { ... },            // optional per-route Secure ADS
        "DialTimeoutMs": 0         // optional per-route dial bound (ms)
      }
    ]
  }
}
```

`DialTimeoutMs` (milliseconds) overrides the default 10 s route-dial bound
per route; it covers the TCP connect, the TLS handshake, and the
connect-info exchange. AdsLib clients give up on a request after ~5 s, so a
lower bound lets the router's precise AMS error code reach them before their
own timeout fires.

See [`../config.json.example`](../config.json.example) for a runnable full
example (two remote routes).

## Ports

- **Client ports (30000–30127)** are router-allocated: a client sends a
  control request and the router assigns the first free port in the range.
- **Server ports** are statically declared (via the server's registration);
  a registration request with port 0 registers the connection as a *client*.

## Secure ADS (TLS)

TLS is opt-in, configured via `AmsRouter.Tls` (inbound) and
`RemoteConnections[].Tls` (outbound routes). Two modes:

| Mode | Fields | Behaviour |
|---|---|---|
| `SelfSigned` | `Fingerprint`, `CertFile`, `KeyFile` | Pin the peer's SHA-256 certificate fingerprint (hex). |
| `SharedCA` | `CaFile`, `CertFile`, `KeyFile`, optional `Username`/`Password`, `AllowedUsers` | Verify against a shared CA; optional credential checks. |

`Mode` selects the scheme (required). Both modes also accept `IgnoreCn`
(skip hostname verification) and `Hostname` (override the sent SNI
hostname).

The server TLS policy (certificate, SharedCA client verification) is loaded
once at router startup. The full S1–S4 secure-ADS design lives in
[../SECURE_ADS_SPEC.md](../SECURE_ADS_SPEC.md) and
[roadmap.md](roadmap.md).

## Protocol logging

`Logging(on bool)` toggles this router's protocol logging; **off by
default**. When on, every inbound request frame prints to stderr with a
`[dispatch]` prefix (target NetId:port, command, payload length, invoke
id) — the single entry point for both local and remote routing. This is
separate from the router's always-on operational lines (errors and
warnings only). Debugging aid only (console, no file logging); call sites
are guarded by `Enabled()`, so the hot path stays allocation-free while
off.

## Help

- **Why is it built this way?** [roadmap.md](roadmap.md) carries the design
  rationale and history.
- **Wire-level questions** — the [integration harness](../integration/README.md)
  drives this router with Beckhoff's C++ AdsLib client.
- **Stack overview** — the [root README](../README.md).

## Authors

- **Peter Zerlauth** — project owner and maintainer.

The implementation was written by an AI coding agent (OpenCode) working
under Peter's direction.

## Version History

Current pre-release: **v0.5.0-pre-release-2026-12-23**. The Unreleased
(2026-12-28) cycle adds the zero-alloc `Into` read/write family, Go-type
reflection symbols, and the docs refresh — full history in
[CHANGELOG.md](../CHANGELOG.md).

## License

GPL-3.0 — see [LICENSE](../LICENSE). The vendored C++ reference under
`third_party/ADS/` remains under its own MIT license (Beckhoff Automation
GmbH & Co. KG).

## Acknowledgments

- **Beckhoff Automation GmbH & Co. KG** — the ADS protocol and the C++
  AdsLib reference implementation ([third_party/ADS/](../third_party/ADS/)),
  used for wire-parity verification and benchmarks.
- README structure follows [DomPizzie's README template](https://gist.github.com/DomPizzie/7a5ff55ffa9081f2de27c315f5018afc).