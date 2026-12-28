# TwinCAT ADS — Go implementation

A dependency-free Go implementation of Beckhoff's **ADS** (Automation Device
Specification) protocol — the wire protocol that TwinCAT PLCs and Beckhoff's
tools speak. The goal is full parity with Beckhoff's C++ **AdsLib** on the
server side: existing ADS clients (AdsLib-based tools, Beckhoff's AdsTool
CLI, your own C++ code) can talk to a Go server unchanged, byte for byte.

Everything here is standard-library Go — no external dependencies, no CGO.

## The stack

A real TwinCAT system is wired as one router per PC, with clients and servers
opening AMS ports on it. This repository mirrors that shape:

- **[Router](router/README.md)** (`router/`) — one per PC (TCP :48898): AMS
  port namespace, frame routing, router↔router TLS (Secure ADS), JSON config.
  API: [router/README.md](router/README.md) · design:
  [router/roadmap.md](router/roadmap.md)
- **[Server](server/README.md)** (`server/`) — an ADS server with an
  in-memory symbol table: add symbols in Go, any ADS client reads and writes
  them. Full command set, notifications, RPC, file access, handler hooks.
  API: [server/README.md](server/README.md) · design:
  [server/roadmap.md](server/roadmap.md)
- **[Client](client/README.md)** (`client/`) — a synchronous client (one
  outstanding request per port), mirroring AdsLib's `AdsSyncApi` style.
  API: [client/README.md](client/README.md) · design:
  [client/roadmap.md](client/roadmap.md)
- **[Protocol](ads/roadmap.md)** (`ads/`) — the wire format itself: AMS
  NetIds, headers, frames, symbol entries, data types, RPC codecs.
  Details: [ads/roadmap.md](ads/roadmap.md)

Runnable services: `cmd/adsrouter`, `cmd/adsserver`, `cmd/adsclient`.

## Quick start

On one machine, three terminals are all it takes:

```bash
config.json
{
  "AmsRouter": {
    "Name": "LocalSystem",
    "NetId": "169.168.0.1.1.1",
    "TcpPort": 48898
  }
}

go run ./cmd/adsrouter -config config.json

# 2. Server — registers on the local router and serves a small sample
#    symbol table (MAIN.byByte, MAIN.iInt, …) on AMS port 26000.
go run ./cmd/adsserver -port 26000

# 3. Client — demo that reads and writes MAIN.byByte on that server.
go run ./cmd/adsclient
```

The libraries are just as usable on their own: `server.NewServer` +
`Table().Add(...)` + `Serve`, and `client.NewClient` + `Connect` + typed
`Read`/`Write`.

## Coverage

Full ADS command set (READ / WRITE / READ_WRITE / READ_STATE / WRITE_CONTROL
/ READ_DEVICE_INFO), symbol index groups 0xF003–0xF00C + 0xF100, device
notifications (SERVERCYCLE / ONCHA), rich types (STRING/WSTRING, BIGTYPE,
arrays, packed structs), RPC (0xF00D/0xF00E), jailed file service, SysServ
state + reconfig, opt-in process spawning, Secure ADS (router↔router TLS,
S1–S4; pre-shared keys S5 are a documented gap — see
[SECURE_ADS_SPEC.md](SECURE_ADS_SPEC.md)), and opt-in protocol logging
(`Logging(true)`, off by default). Design history lives in the per-package
roadmaps below.

## Verified & benchmarked

The integration harness drives the Go stack with the vendored C++ AdsLib and
Beckhoff's AdsTool CLI — byte-level wire parity (`integration/...`; one-time
C++ build via `integration/*/cxx/build.sh`). The benchmark sweep (136 cells
per client, 1 B–1 MiB, concurrency 1–64) has Go leading overall: parity
geomean 1.27 on the 2026-12-28 run. Method and results:
[benchmark/README.md](benchmark/README.md).

## Testing

```bash
go test -race -count=1 ./...           # full Go suite (the correctness gate)
go test -tags cxx ./integration/...    # C++ AdsLib + AdsTool harnesses
go test -tags benchmark ./benchmark/   # opt-in in-process microbenchmarks
golangci-lint run                      # lint gate (CI runs it on Linux)
```

## Documentation map

| Document | What's in it |
|---|---|
| [roadmap.md](roadmap.md) | Master plan: milestones, phases, design decisions |
| [ads/roadmap.md](ads/roadmap.md) | Wire protocol details (steps A1–A7) |
| [router/README.md](router/README.md) | Router public API + config format |
| [router/roadmap.md](router/roadmap.md) | Router service: ports, routes, dispatch, TLS (R1–R8) |
| [client/README.md](client/README.md) | Client public API reference |
| [client/roadmap.md](client/roadmap.md) | Client design history (C1–C7) |
| [server/README.md](server/README.md) | Server public API reference |
| [server/roadmap.md](server/roadmap.md) | Server: symbol table, handler, notifications (S1–S10) |
| [SECURE_ADS_SPEC.md](SECURE_ADS_SPEC.md) | Secure ADS (TLS) specification + S1–S6 roadmap |
| [GO-PORT-ANALYSIS.md](GO-PORT-ANALYSIS.md) | File-by-file analysis of the C++ reference |
| [benchmark/README.md](benchmark/README.md) | Benchmark harness, wire parity, results |
| [CHANGELOG.md](CHANGELOG.md) | Version history |

## License

GPL-3.0 — see [LICENSE](LICENSE). The vendored C++ reference under
`third_party/ADS/` remains under its own MIT license (Beckhoff Automation
GmbH & Co. KG); MIT code may be included in a GPL-3.0 work, and that tree
keeps its original notice.