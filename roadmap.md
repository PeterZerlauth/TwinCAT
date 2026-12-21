# Roadmap — Beckhoff ADS C++ → Go (master)

Module: `github.com/PeterZerlauth/Beckhoff` · Source reference: `ADS/`
(Beckhoff/ADS C++ library, MIT). Full file-by-file analysis:
[`GO-PORT-ANALYSIS.md`](GO-PORT-ANALYSIS.md).

A simple, **dependency-free** (Go stdlib only) ADS stack: a shared protocol
package, an AMS **router** service, a synchronous **client**, and an ADS
**server**. Each component runs as its own service process.

## Per-package roadmaps (detailed)
| Package | Roadmap | Contents |
|---------|---------|----------|
| `ads/` | [ads/roadmap.md](ads/roadmap.md) | wire protocol: NetId, Addr, cmd ids, errors, headers, frame codec, symbols (A1–A7) |
| `router/` | [router/roadmap.md](router/roadmap.md) | AMS router service: ports, routes, listener, dispatch, registration (R1–R7) |
| `client/` | [client/roadmap.md](client/roadmap.md) | synchronous client: dial, port, read/write, state, device info (C1–C7) |
| `server/` | [server/roadmap.md](server/roadmap.md) | ADS server: symbol table, command handler, device info, registration (S1–S6) |

## Ground rules
- **No external dependencies** — standard library only (`net`, `encoding/binary`, `sync`, …).
- **Client is synchronous** — blocking request/response, one outstanding request
  per port, no async/callback machinery.
- **Flat & simple** — no nested/closure-heavy functions unless truly needed.
- **Minimal** — only what is required to speak ADS end-to-end.

## Explicitly NOT in scope (for the start)
- `ECatAccess`, `MasterDcStatAccess` (EtherCAT) — not needed.
- Logger / `Log.cpp` — no logging framework; plain `error` returns only.
- Secure ADS / TLS (`TlsSocket`, `TlsConfig`) — deferred.
- `RegistryAccess`, `RTimeAccess`, `LicenseAccess`, `SysServAccess`, `AdsFile`
  (system-service modules) — not needed.
- `RouterAccess` (PCI scan etc.) — not needed.
- Async client + notification ring-buffer/dispatcher threads — deferred
  (notifications are phase 2).
- TwinCAT SDK DLL shims (`TwinCAT/`) — not needed.
- A bundled "standalone server+router" monolith — router / client / server stay
  separate, individually runnable services.

## Architecture

```
        PC A                              PC B
┌───────────────────────────┐   ┌───────────────────────────┐
│  router (service)         │   │  router (service)         │
│  listens TCP :48898       │◄──┤  listens TCP :48898       │
│  AMS ports 30000..30127   │   │                           │
│  ┌────────┐  ┌─────────┐  │   │  ┌─────────────────────┐  │
│  │ client │  │ server  │  │   │  │ server (symbol tab) │  │
│  └────────┘  └─────────┘  │   │  └─────────────────────┘  │
└───────────────────────────┘   └───────────────────────────┘
```
- One router per PC; it owns TCP :48898 and the AMS port namespace.
- Clients open AMS ports and send requests to any NetId (local or remote).
- Servers register AMS ports and receive requests addressed to them.
- Routers forward frames for remote NetIds to each other.
- Wire: `[AmsTcpHeader 6B][AoEHeader 32B][payload]`, little-endian, on TCP.

## Build order (milestones)

### Milestone 1 — `ads/` protocol package
Steps A1–A7 in [ads/roadmap.md](ads/roadmap.md). Pure functions + unit tests
(NetId, headers, frame codec, symbol blob). No networking yet.
**Exit:** `go test ./ads/` green.

### Milestone 2 — localhost round-trip
`router/` R1–R5 + `server/` S1–S4 + `client/` C1–C5, wired together in one
test process: client → router → in-memory server; READ/WRITE of a symbol by
name round-trips; error codes propagate.
**Exit:** integration test green; `cmd/adsserver` + `cmd/adsclient` talk over
real TCP on 127.0.0.1.

### Milestone 3 — router forwarding
`router/` R3 + R6/R7 complete: two router processes on different ports;
client on router A reads/writes a symbol served by router B's server.
**Exit:** cross-router integration test green.

### Milestone 4 — CLI polish
`cmd/adsrouter`, `cmd/adsserver`, `cmd/adsclient` with flags
(`--netid`, `--listen`, `--route`, `--name`, `--value`, …); clean error output.

### Phase 2 (deferred)
- Notifications: server-side ADD/DELDEVICENOTE + DEVICENOTE push; client
  `Notifications(dst, name) <-chan ads.Sample` (blocking, one reader).
- Secure ADS (TLS) — `TlsConfig`/`TlsSocket` semantics are documented in
  GO-PORT-ANALYSIS.md §10 for later.
- More index groups, file access, typed `AdsVariable<T>`-style helpers.

## Design decisions (RESOLVED 2026-12-21)
1. **Port registration** (router R6 / server S5): **config-driven.** The
   router is configured from a JSON file (format below); server AMS ports are
   declared statically in the server's config rather than allocated or
   inferred at runtime. Binding mechanism on connect: a small private
   registration frame (see router R6) — the port *value* always comes from
   config, never from dynamic allocation.
2. **Client ports** (client C2): **router-allocated.** A client sends a
   control request; the router assigns the first free port in 30000–30127 and
   replies with the number (matches C++ `AmsRouter::OpenPort` semantics).
3. **NetId parsing** (ads A1): **strict — return an error** on malformed
   input (deviation from C++ silent-zero; documented in `ads/netid.go`).

## Router configuration (JSON)

The router reads its identity and route table from a JSON config file
(`cmd/adsrouter --config <file>`, default `config.json`):

```json
{
  "AmsRouter": {
    "Name": "MyLocalSystem",
    "NetId": "192.168.1.20.1.1",
    "TcpPort": 48898,
    "RemoteConnections": [
      { "Name": "RemoteSystem1", "Address": "RemoteSystem1", "NetId": "192.168.1.21.1.1", "Type": "TCP_IP" },
      { "Name": "RemoteSystem2", "Address": "192.168.1.22",  "NetId": "192.168.1.22.1.1", "Type": "TCP_IP" }
    ]
  }
}
```

- `Name` — label for this router/system.
- `NetId` — this router's AMS NetId (6 dot-decimal components, strict parse).
- `TcpPort` — TCP listen port (default 48898).
- `RemoteConnections[]` — AMS routes to remote systems (TwinCAT-route
  model): `Address` = hostname (resolved via DNS) or IPv4 dotted-decimal;
  `NetId` = remote AMS NetId; `Type` = `"TCP_IP"` (the only supported type
  for now; reserved for future transports).

Routes are loaded at startup and used by the dispatcher for remote NetIds
(router R3/R5); no `--route` CLI flags.

## File layout (target)
```
github.com/PeterZerlauth/Beckhoff
├─ go.mod                  (module github.com/PeterZerlauth/Beckhoff)
├─ roadmap.md              (this file — master plan)
├─ GO-PORT-ANALYSIS.md     (C++ analysis, all files)
├─ ads/                    (protocol package + roadmap.md)
├─ router/                 (router service + roadmap.md)
├─ client/                 (sync client + roadmap.md)
├─ server/                 (ADS server + roadmap.md)
├─ cmd/
│  ├─ adsrouter/main.go
│  ├─ adsserver/main.go
│  └─ adsclient/main.go
└─ ADS/                    (C++ reference clone, not built)
```