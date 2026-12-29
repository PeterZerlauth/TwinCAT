# TwinCAT / ADS in Go

[![Go Reference](https://pkg.go.dev/badge/github.com/PeterZerlauth/TwinCAT.svg)](https://pkg.go.dev/github.com/PeterZerlauth/TwinCAT)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](LICENSE)

A dependency-free Go implementation of Beckhoff's **ADS** (Automation Device
Specification) protocol — the wire protocol TwinCAT PLCs and Beckhoff's tools
speak. Three packages mirror a real TwinCAT system: a **router** (one per
PC), a **server** (your Go program, visible to every ADS client), and a
**client** (talk to any TwinCAT PLC or ADS device).

Wire compatibility is a test suite, not a claim: the Go stack is driven
end-to-end by Beckhoff's own C++ AdsLib and AdsTool CLI, and in head-to-head
benchmarks the Go client leads overall (parity geomean 1.41×).

## Table of contents

- [Features](#features)
- [Getting Started](#getting-started)
  - [Dependencies](#dependencies)
  - [Installing](#installing)
  - [Executing program](#executing-program)
- [Usage](#usage)
  - [Go libraries](#go-libraries)
  - [plcclient (live PLC CLI)](#plcclient-live-plc-cli)
- [Testing](#testing)
- [Help](#help)
- [Documentation](#documentation)
- [Authors](#authors)
- [Version history](#version-history)
- [License](#license)
- [Acknowledgments](#acknowledgments)

## Features

**The stack** — one router per PC, clients and servers opening AMS ports on
it, exactly like a real TwinCAT installation:

- **[Router](router/README.md)** (`router/`) — AMS port namespace, frame
  routing, remote routes, router↔router TLS (Secure ADS S1–S4), JSON config.
- **[Server](server/README.md)** (`server/`) — an in-memory symbol table:
  add symbols in Go, and any ADS client can read and write them. Device
  notifications, RPC, jailed file service, handler hooks.
- **[Client](client/README.md)** (`client/`) — a synchronous API mirroring
  AdsLib's `AdsSyncApi`: one outstanding request per port, typed
  reads/writes, notifications.
- **[Protocol](ads/)** (`ads/`) — the wire format itself: AMS NetIds,
  headers, frames, symbol entries, data types, RPC codecs.

**Coverage** — full ADS command set (READ / WRITE / READ_WRITE / READ_STATE /
WRITE_CONTROL / READ_DEVICE_INFO), symbol index groups 0xF003–0xF00C + 0xF100,
data type upload (0xF00E/0xF00F), PLC symbol attributes on upload entries,
device notifications (SERVERCYCLE / ONCHA),
rich types (STRING/WSTRING, BIGTYPE, arrays, aligned/packed structs, Go-type
reflection), RPC (0xF011/0xF012), jailed file service, SysServ state + reconfig,
opt-in process spawning, and opt-in protocol logging. Secure ADS S1–S4 is
implemented end-to-end (pre-shared keys S5 are a documented gap — see
[SECURE_ADS_SPEC.md](SECURE_ADS_SPEC.md)).

Everything is standard-library Go — no external dependencies, no CGO — so it
builds and runs anywhere Go does.

## Getting Started

### Dependencies

- **Go 1.27+** — the only hard requirement.
- Optional: `g++` + `cmake` for the C++ integration harness, and a live
  TwinCAT system for the `realtc` tests and the `plcclient` CLI.

### Installing

Fetch the latest version from any module of your own:

```bash
go get github.com/PeterZerlauth/TwinCAT
```

That resolves to the newest commit on `main` (the project is in pre-release,
so consumers get a pseudo-version until a tagged release exists). Or clone
and build from source:

```bash
git clone https://github.com/PeterZerlauth/TwinCAT.git
cd TwinCAT
go build ./...
```

### Executing program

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

## Usage

### Go libraries

The client is one `Connect` and typed reads/writes:

```go
c := client.NewClient()
defer c.Close()
if err := c.Connect("127.0.0.1.1.1", 26000); err != nil {
    log.Fatal(err)
}

v, err := c.ReadAny("MAIN.byByte")     // typed read
err = c.WriteAny("MAIN.byByte", uint8(42))
```

The server side is just as small — `server.NewServer`, `Table().Add(...)`,
`Serve` — and the full API surface is documented in the
[per-package READMEs](#documentation).

### plcclient (live PLC CLI)

[`cmd/plcclient`](cmd/plcclient/README.md) is a ready-made command-line
client for poking at a **real** TwinCAT system by hand:

```bash
./cmd/plcclient/run.sh state                     # is the PLC up?
./cmd/plcclient/run.sh -symbol MAIN.x read       # typed read
./cmd/plcclient/run.sh -symbol MAIN.x write 42   # typed write
./cmd/plcclient/run.sh watch                     # live value monitor
```

The test symbols it expects ship as importable TwinCAT XML
(`.TcPOU`/`.TcDUT` in `cmd/plcclient/plc/`, import steps in its README).

### adsrouter (AMS router CLI)

`cmd/adsrouter` is the standalone router binary. Full console help —
CLI flags, the complete config schema (listener, Secure ADS TLS block,
`RemoteConnections` routes) and examples — is built in:

```bash
adsrouter -h        # or /h, -help, /help, help
adsrouter -config /etc/ads/router.json -log
```

Without `-config`, a missing `./config.json` runs zero-config
(plain AMS on port 48898, no routes); an explicitly named file must
exist or the router prints the error plus help and exits. The config
format is documented in [router/README.md](router/README.md).

## Testing

```bash
go test -race -count=1 ./...           # full Go suite (the correctness gate)
go test -tags cxx ./integration/...    # C++ AdsLib + AdsTool harnesses
go test -tags benchmark ./benchmark/   # opt-in in-process microbenchmarks
staticcheck ./...                      # static analysis (CI runs it on Linux)
golangci-lint run                      # lint gate (CI runs it on Linux)
```

CI fails the run if a C++ harness test skips — a green suite means the
Beckhoff clients really ran. Details:
[integration/README.md](integration/README.md).

## Help

- **Wire-level questions** ("does my frame match TwinCAT?") — the
  [integration harness](integration/README.md) drives the Go stack with
  Beckhoff's real clients; run it and compare.
- **Debugging a live PLC** — start with
  [`cmd/plcclient`](cmd/plcclient/README.md) (`state`, `info`, `list`), then
  the [benchmark README](benchmark/README.md) for timing questions.
- **Protocol details** — [SECURE_ADS_SPEC.md](SECURE_ADS_SPEC.md) for the
  TLS layer, [GO-PORT-ANALYSIS.md](GO-PORT-ANALYSIS.md) for a file-by-file
  map of the C++ reference.
- Something looks wrong? Open an issue on
  [GitHub](https://github.com/PeterZerlauth/TwinCAT).

## Documentation

| Document | What's in it |
|---|---|
| [router/README.md](router/README.md) | Router public API + config format |
| [client/README.md](client/README.md) | Client public API reference |
| [server/README.md](server/README.md) | Server public API reference |
| [integration/README.md](integration/README.md) | C++ AdsLib/AdsTool harnesses + live-PLC test suite |
| [cmd/plcclient/README.md](cmd/plcclient/README.md) | Manual CLI for reading/writing a live PLC |
| [benchmark/README.md](benchmark/README.md) | Benchmark harness, wire parity, results |
| [SECURE_ADS_SPEC.md](SECURE_ADS_SPEC.md) | Secure ADS (TLS) specification |
| [GO-PORT-ANALYSIS.md](GO-PORT-ANALYSIS.md) | File-by-file analysis of the C++ reference |
| [deep_dive_cpp_vs_go.md](deep_dive_cpp_vs_go.md) | C++ vs Go design deep dive, benchmark topologies |
| [CHANGELOG.md](CHANGELOG.md) | Version history |

## Authors

- **Peter Zerlauth** — project owner and maintainer.

The implementation itself was written by an AI coding agent (OpenCode)
working under Peter's direction — the commit history shows the split.

## Version History

### Unreleased (2026-12-28)

- Zero-allocation `Into` read/write family (`ReadByNameInto`,
  `ReadByHandleInto`, `ReadWriteInto`).
- Go type-system reflection codec: register symbols straight from a Go type
  (`AddReflectSymbol`), with live pointer binding.
- RPC registration consolidated onto `RegisterRpc`; docs refresh.

### v0.5.0-pre-release-2026-12-23

- First public pre-release: the Go-vs-AdsLib-vs-C# benchmark harness with
  full results, plus the complete documentation set.

Full history: [CHANGELOG.md](CHANGELOG.md).

## License

GPL-3.0 — see [LICENSE](LICENSE). The vendored C++ reference under
`third_party/ADS/` remains under its own MIT license (Beckhoff Automation
GmbH & Co. KG); MIT code may be included in a GPL-3.0 work, and that tree
keeps its original notice.

## Acknowledgments

- **Beckhoff Automation GmbH & Co. KG** for the ADS protocol and the C++
  AdsLib reference implementation (vendored under `third_party/ADS/` as a
  git submodule) — used for wire-parity verification and benchmarks.
- README structure follows
  [DomPizzie's README template](https://gist.github.com/DomPizzie/7a5ff55ffa9081f2de27c315f5018afc).