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
  API: [router/README.md](router/README.md)
- **[Server](server/README.md)** (`server/`) — an ADS server with an
  in-memory symbol table: add symbols in Go, any ADS client reads and writes
  them. Full command set, notifications, RPC, file access, handler hooks.
  API: [server/README.md](server/README.md)
- **[Client](client/README.md)** (`client/`) — a synchronous client (one
  outstanding request per port), mirroring AdsLib's `AdsSyncApi` style.
  API: [client/README.md](client/README.md)
- **[Protocol](ads/)** — the wire format itself: AMS
  NetIds, headers, frames, symbol entries, data types, RPC codecs.

Runnable services: `cmd/adsrouter`, `cmd/adsserver`, `cmd/adsclient`;
[`cmd/plcclient`](cmd/plcclient/README.md) is a manual read/write CLI for a
live PLC — build and run it with `cmd/plcclient/run.sh`. The test symbols it
expects live in `integration/realtc/plc/` (a copy ships in `cmd/plcclient/`);
importable TwinCAT `.TcPOU`/`.TcDUT` versions are in `cmd/plcclient/plc/`.

## Quick start

On one machine, three terminals are all it takes:

```bash
# 1. Router — binds TCP :48898 and owns the AMS port namespace.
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

# 2. Server — registers on the local router and serves a small sample
#    symbol table (MAIN.byByte, MAIN.iInt, …) on AMS port 26000.
go run ./cmd/adsserver -port 26000

# 3. Client — demo that reads and writes MAIN.byByte on that server.
go run ./cmd/adsclient
```

The libraries are just as usable on their own: `server.NewServer` +
`Table().Add(...)` + `Serve`, and `client.NewClient` + `Connect` + typed
`ReadAny`/`WriteAny`.

## Installation

Fetch the latest version from any module of your own:

```bash
go get github.com/PeterZerlauth/TwinCAT
```

That resolves to the newest commit on `main` (the project is in
pre-release, so consumers get a pseudo-version until a tagged release
exists). Then import what you need, e.g. `client` or `server`.

## Coverage

Full ADS command set (READ / WRITE / READ_WRITE / READ_STATE / WRITE_CONTROL
/ READ_DEVICE_INFO), symbol index groups 0xF003–0xF00C + 0xF100, device
notifications (SERVERCYCLE / ONCHA), rich types (STRING/WSTRING, BIGTYPE,
arrays, packed structs), RPC (0xF00D/0xF00E), jailed file service, SysServ
state + reconfig, opt-in process spawning, Secure ADS (router↔router TLS,
S1–S4; pre-shared keys S5 are a documented gap — see
[SECURE_ADS_SPEC.md](SECURE_ADS_SPEC.md)), and opt-in protocol logging
(`Logging(true)`, off by default).

## Verified & benchmarked

The integration harness drives the Go stack with the vendored C++ AdsLib and
Beckhoff's AdsTool CLI — byte-level wire parity
([integration/README.md](integration/README.md); one-time C++ build via
`integration/*/cxx/build.sh`). The benchmark sweep compares the Go stack
against C++ AdsLib and a C# full-stack baseline across 1 B–1 MiB payloads and
concurrency 1–64, with Go leading overall: parity geomean 1.41 on the
2026-12-28g run. Method and results: [benchmark/README.md](benchmark/README.md).

## Testing

```bash
go test -race -count=1 ./...           # full Go suite (the correctness gate)
go test -tags cxx ./integration/...    # C++ AdsLib + AdsTool harnesses
go test -tags benchmark ./benchmark/   # opt-in in-process microbenchmarks
staticcheck ./...                      # static analysis (CI runs it on Linux)
golangci-lint run                      # lint gate (CI runs it on Linux)
```

## Documentation map

| Document | What's in it |
|---|---|
| [router/README.md](router/README.md) | Router public API + config format |
| [client/README.md](client/README.md) | Client public API reference |
| [server/README.md](server/README.md) | Server public API reference |
| [integration/README.md](integration/README.md) | C++ AdsLib/AdsTool harnesses + live-PLC test suite |
| [cmd/plcclient/README.md](cmd/plcclient/README.md) | Manual CLI for reading/writing a live PLC |
| [SECURE_ADS_SPEC.md](SECURE_ADS_SPEC.md) | Secure ADS (TLS) specification |
| [GO-PORT-ANALYSIS.md](GO-PORT-ANALYSIS.md) | File-by-file analysis of the C++ reference |
| [deep_dive_cpp_vs_go.md](deep_dive_cpp_vs_go.md) | C++ vs Go design deep dive, benchmark topologies |
| [benchmark/README.md](benchmark/README.md) | Benchmark harness, wire parity, results |
| [CHANGELOG.md](CHANGELOG.md) | Version history |

## License

GPL-3.0 — see [LICENSE](LICENSE). The vendored C++ reference under
`third_party/ADS/` remains under its own MIT license (Beckhoff Automation
GmbH & Co. KG); MIT code may be included in a GPL-3.0 work, and that tree
keeps its original notice.