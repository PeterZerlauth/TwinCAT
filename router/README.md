# `router` — AMS router

One router per PC: it listens on TCP :48898, answers broadcast search on
UDP :48899, owns the AMS port namespace, and routes frames between local
servers, local clients, and other routers.

## Description

A real TwinCAT installation wires one router per PC; this package is that
router, in pure Go. Router↔router traffic can be tunnelled over TLS
(Secure ADS S1–S4), and the router is configured from a JSON file — or it
runs zero-config from sensible defaults when no file is present.

Design rationale and history live in the [root README](../../README.md); this
file documents the public API and the config format.

## Getting Started

### Dependencies

- Go 1.27+ — standard library plus `golang.org/x/crypto` (PKCS#12
  identity loading only); no CGO.
- Optional: a JSON config file (a missing file selects zero-config
  defaults — see *Executing program* below).

### Installing

```bash
go get github.com/PeterZerlauth/TwinCAT
```

Then `import "github.com/PeterZerlauth/TwinCAT/router"`, or run the
standalone service straight from a checkout: `go run ./cmd/ads-router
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
go run ./cmd/ads-router -config config.json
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
ADS off, UDP listener off. A sparse config works the same way: absent
fields take defaults, explicit values are kept.

## API

| Method | Description |
|---|---|
| `NewRouter(configPath string) (*Router, error)` | Load JSON config, build the router; a missing file selects zero-config defaults. |
| `NewRouterWithNetId(netId ads.NetId, listenAddr string) *Router` | Programmatic construction (tests, embedding). |
| `Run() error` | Start and block until `Stop`. |
| `Start() error` / `Wait()` | Async twin of `Run`. |
| `Stop() error` | Shut down listeners and connections. |
| `Address() string` / `ListenAddress() string` | Bound listen address. |
| `NetId() ads.NetId` / `Name() string` | Router identity. |
| `EnableUDP(addr string)` | Turn on the UDP services listener; call before `Start`/`Run` (library opt-in). |
| `UDPListenAddress() string` / `UDPAddress() string` | Configured / bound UDP address (empty when off). |
| `RouteCount() int` | Number of configured remote routes. |
| `SecureOnly() bool` | Whether `AllowUnsecureAds=false` disabled the plain listener. |
| `AddRoute(netId ads.NetId, gateway string) error` | Add a remote route at runtime. |
| `AddRouteWithTLS(netId ads.NetId, gateway string, tlsConfig *TlsConfig) error` | Same with a Secure ADS route. |
| `DeleteRoute(netId ads.NetId) error` | Remove a route. |
| `LoadConfig(path string) (*RouterConfig, error)` / `ParseConfig(data []byte)` | Config loading helpers. |

## Config format

```jsonc
{
  "AmsRouter": {
    "Name": "LocalSystem",        // label
    "NetId": "169.168.0.1.1.1",   // this router's AMS identity
    "TcpPort": 48898,             // plain ADS listener
    "UdpPort": 48899,             // UDP discovery/ADDROUTE listener (default 48899)
    "TlsPort": 8016,              // Secure ADS listener (default 8016)
    "AllowUnsecureAds": true,     // false: Secure ADS only (see below)
    "Logging": { "Level": "Information", "File": "" },
    "Tls": { ... },               // inbound listener TLS identity (opt-in)
    "RemoteConnections": [        // other routers to tunnel to
      {
        "Name": "PLC2",
        "Address": "192.168.1.20",
        "NetId": "192.168.1.20.1.1",
        "Type": "TCP_IP",
        "Tls": { ... }             // optional per-route Secure ADS
      }
    ]
  }
}
```

Every route dial is bounded at a fixed 10 s — covering the TCP connect, the
TLS handshake, and the connect-info exchange — so a peer that stalls
mid-dial cannot wedge the route. The exchange deadline is cleared once the
route is up, so AMS traffic itself stays unbounded.

### Environment overrides

Single values can be overridden without editing the file, using
`AmsRouter__`-prefixed variables (double underscore): `Name`, `NetId`,
`TcpPort`, `TlsPort`, `UdpPort`, `AllowUnsecureAds`, `Logging__Level`
and `Logging__File` (e.g. `AmsRouter__TcpPort=49000`).
`RemoteConnections` and `Tls` settings stay file-only.

## Ports

- **Client ports (30000–30127)** are router-allocated: a client sends a
  control request and the router assigns the first free port in the range.
- **Server ports** are statically declared (via the server's registration);
  a registration request with port 0 registers the connection as a *client*.

## UDP services (discovery + ADDROUTE)

The UDP listener (default `:48899`) mirrors what the TwinCAT System
Service does on real hardware: it answers **broadcast search** (service 1)
so XAE/TwinCAT discovery finds the router, and **ADDROUTE** (service 6) so
a peer can install a route over UDP. Both share one socket; the reply
carries the router's NetId, the SYSTEM_SERVICE port (10000), and — for
discovery — HOST_NAME, OS_DATA and VERSION tags (router version, kept in
sync with the `VERSION` file). Malformed datagrams are dropped, never
answered.

The library is opt-in: call `EnableUDP(addr)` before `Start`/`Run`, or set
`AmsRouter.UdpPort` in the config. `cmd/ads-router` defaults to `:48899` when
the config leaves `UdpPort` unset — real TwinCAT routers always answer
broadcast searches, so allow UDP 48899 inbound in firewalls.

Not implemented yet: FINGERPRINT (tag 18), DEL_ROUTE (service 7) and
UNKNOWN_REQUEST (service 8).

## Secure ADS (TLS)

TLS is opt-in, configured via `AmsRouter.Tls` (inbound) and
`RemoteConnections[].Tls` (outbound routes). Two modes:

| Mode | Fields | Behaviour |
|---|---|---|
| `SelfSigned` | `Fingerprint`, identity | Pin the peer's SHA-256 certificate fingerprint (hex). |
| `SharedCA` | `CaFile`, identity, optional `Username`/`Password`, `AllowedUsers` | Verify against a shared CA; optional credential checks. |

The identity is either the PEM pair (`CertFile` + `KeyFile`) or a
PKCS#12 file (`PfxFile` + `PfxPassword`); the two forms are mutually
exclusive. PKCS#12 files must use the classic algorithms (SHA-1 MAC,
3DES/RC2 key encryption, e.g. `openssl pkcs12 -export -macalg sha1
-keypbe PBE-SHA1-3DES -certpbe PBE-SHA1-3DES`) — the Go decoder does
not support PBES2/AES or SHA-256 MACs.

`Mode` selects the scheme (required). Both modes also accept `IgnoreCn`
(skip hostname verification) and `Hostname` (override the sent SNI
hostname).

The server TLS policy (certificate, SharedCA client verification) is loaded
once at router startup.

### Secure-only mode

`"AllowUnsecureAds": false` turns the router into a Secure ADS-only
endpoint: the plain TCP listener is not bound, `AmsRouter.Tls` is
required, and every `RemoteConnections` entry must carry its own `Tls`
block — all validated at startup. Omitting the key (the default) keeps
plain ADS enabled, so existing configs are unaffected.

### TLS 1.3 requirement

Go's `crypto/tls` no longer implements the DHE-RSA cipher suites that
TwinCAT targets use for TLS 1.2 (`TLS_DHE_RSA_WITH_AES_256_CBC_SHA256`
and `TLS_DHE_RSA_WITH_AES_128_CBC_SHA256`), so a default-configured
TwinCAT endpoint cannot complete TLS 1.2 with this router. Negotiate
TLS 1.3 instead: on the TwinCAT side set `<Version>tlsv1.3</Version>`
in the route's `Tls` section (StaticRoutes.xml / router config). Note
that TwinCAT itself refuses Secure ADS over loopback (127.0.0.1).

## Protocol logging

Logging is slog-backed; the default level is **Error**, so only
failures that stop the app reach stderr. Operational records
(listen addresses, routes added, client connect/disconnect,
shutdown) appear at Information. The `AmsRouter.Logging` config
block tunes it:

```json
"Logging": {
  "Level": "Information",
  "File": "/var/log/ads-router/ads-router.log"
}
```

`Level` accepts the .NET-style names Trace, Debug, Information,
Warning, Error and Critical (case-insensitive). `File` is optional:
empty (the default) logs to stderr; a path appends slog text records
to that file (parents are created). There is **no rotation** — point
logrotate at the file. The `ads-router -log <slog.Level int>` flag
overrides `Level` when passed explicitly.

`Debug` adds the AMS frame traces: every dispatched request frame
prints with a `fn=` attribute (target NetId:port, command, payload
length, invoke id) — the single entry point for both local and remote
routing. `Logging(level slog.Level)` sets the level programmatically.
Call sites are guarded by `Enabled()`, so the hot path stays
allocation-free above Debug.

## Help

- **Wire-level questions** — the [integration harness](../integration/README.md)
  drives this router with Beckhoff's C++ AdsLib client.
- **Stack overview** — the [root README](../../README.md).

## Authors

- **Peter Zerlauth** — project owner and maintainer.

The implementation was written by an AI coding agent (OpenCode) working
under Peter's direction.

## Version History

Current pre-release: **v0.5.0-pre-release-2026-12-23**. The Unreleased
(2026-12-28) cycle adds the zero-alloc `Into` read/write family, Go-type
reflection symbols, slog-based protocol logging, and the docs refresh —
full history in the [root README](../../README.md#version-history).

## License

MIT — see [LICENSE](../../LICENSE). The vendored C++ reference under
`internal/third_party/ADS/` remains under its own MIT license (Beckhoff Automation
GmbH & Co. KG).

## Acknowledgments

- **Beckhoff Automation GmbH & Co. KG** — the ADS protocol and the C++
  AdsLib reference implementation ([internal/third_party/ADS/](../third_party/ADS/)),
  used for wire-parity verification.