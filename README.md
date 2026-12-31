# TwinCAT / ADS in Go

[![Go Reference](https://pkg.go.dev/badge/github.com/PeterZerlauth/TwinCAT.svg)](https://pkg.go.dev/github.com/PeterZerlauth/TwinCAT)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

A dependency-free Go implementation of Beckhoff's **ADS** (Automation Device
Specification) protocol — the wire protocol TwinCAT PLCs and Beckhoff's tools
speak. Three packages mirror a real TwinCAT system: a **router** (one per
PC), a **server** (your Go program, visible to every ADS client), and a
**client** (talk to any TwinCAT PLC or ADS device).

Wire compatibility is a test suite, not a claim: the Go stack is driven
end-to-end by Beckhoff's own C++ AdsLib and AdsTool CLI.

## Table of contents

- [Features](#features)
- [Getting Started](#getting-started)
  - [Dependencies](#dependencies)
  - [Installing](#installing)
  - [Executing program](#executing-program)
- [Usage](#usage)
  - [Go libraries](#go-libraries)
  - [Protocol logging](#protocol-logging)
  - [RPC methods](#rpc-methods)
  - [Listing symbols](#listing-symbols)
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
opt-in process spawning, and slog-based logging (optional log file). Secure
ADS S1–S4 is implemented end-to-end (pre-shared keys S5 are a documented gap).

Everything is plain Go with no CGO. The core is standard-library only; the
two external dependencies are `golang.org/x/crypto` (PKCS#12 identities in
the router) and `kardianos/service` (the Windows service wrapper in
`cmd/ads-router`) — so it builds and runs anywhere Go does.

## Getting Started

### Dependencies

- **Go 1.27+** — the only hard requirement.
- Optional: `g++` + `cmake` for the C++ integration harness, and a live
  TwinCAT system for the `realtc` tests.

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
go run ./cmd/ads-router -config config.json

# 2. Server — registers on the local router and serves a small sample
#    symbol table (MAIN.byByte, MAIN.iInt, …) on AMS port 26000.
go run ./cmd/ads-server -port 26000

# 3. Client — demo that reads and writes MAIN.byByte on that server.
go run ./cmd/ads-client
```

Each tool under `cmd/` is its own Go module as well — `cd cmd/ads-router`
and `go run .` behaves the same way; the `go.work` at the repo root
ties the tools to the library module.

For day-to-day router work the `internal/Makefile` has lifecycle tasks
(`make -C internal` alone lists them):

```bash
make -C internal run      # foreground; Ctrl+C stops it
make -C internal start    # background; the terminal stays free
make -C internal stop     # clean SIGTERM shutdown — no Ctrl+C needed
make -C internal status   # is it running?
make -C internal logs     # follow /tmp/ads-router.log
```

Background mode keeps its pid in `/tmp/ads-router.pid` and its log in
`/tmp/ads-router.log`, so `make -C internal stop` works even where the terminal
does not deliver Ctrl+C — notably `go run`, which does not reliably
relay signals to the child process it spawns.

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

### Protocol logging

All loggers are slog-backed and default to **Error** — only failures
that stop the app show. The router emits operational records at
Information (listen addresses, routes, client connect/disconnect,
shutdown) when the level allows; `Debug` adds the AMS frame
traces: every inbound frame (target NetId:port, command, payload
length, invoke id), the UDP discovery/ADDROUTE exchanges, server
requests (`req src=… cmd=… len=…`), and client `->` requests / `<-`
responses including the first 12 bytes of each response payload in
hex. The hot path is guarded by `Enabled()`, so a logger above Debug
costs nothing.

`cmd/ads-router` configures logging through the `AmsRouter.Logging`
block — `Level` takes the .NET-style names (Trace, Debug, Information,
Warning, Error, Critical), `File` an optional log file (empty =
stderr, no rotation):

```json
"Logging": { "Level": "Debug", "File": "/var/log/ads-router/ads-router.log" }
```

The `-log` flag (a `slog.Level` int) overrides `Level` when passed
explicitly:

```bash
ads-router -config config.json -log -4   # debug frames
```

`cmd/ads-server` and `cmd/ads-client` have no log flag; use the library
setters (`Logging(level slog.Level)`).

### RPC methods

A Go function becomes a PLC-style RPC method with `server.RegisterRpc`,
which reflects over the handler's signature to build the parameter
declaration. Handlers take 0 or 1 return values and only scalar types —
`bool`, `int8/16/32/64`, `uint8/16/32/64`, `float32/64`, and fixed
`[N]byte`/`[N]uint16` for STRING/WSTRING (a bare `string` has no buffer
size and is rejected; variadic handlers too):

```go
server.RegisterRpc(s, "MAIN.calc", "Sum",
    func(a, b int32) int32 { return a + b })
```

On the client, `InvokeRpc` maps struct fields positionally onto the
declaration — the first `out` field receives the return value, pass `nil`
for a side the method does not have. The parameter declaration (index
group 0xF012) is fetched once per method and cached, so repeat calls go
straight to the 0xF011 invoke:

```go
type sumIn struct{ A, B int32 }
type sumOut struct{ Ret int32 }

var out sumOut
err := c.InvokeRpc("MAIN.calc", "Sum", &sumIn{A: 3, B: 4}, &out)
// out.Ret == 7
```

For method calls against a real TC3 PLC (instead of a Go server),
`InvokeRpcMethod` uses the TC3 `"<symbol>#<method>"` handle and a single
0xF005 read/write instead.

### Listing symbols

`ListSymbols` walks the symbol upload index groups — 0xF00B for the blob
size, then the 0xF00C blob — and returns the device's whole symbol table:
name, PLC type name, data type, size, offset, comment and PLC attributes
per entry. It also populates the client's name cache, so later
`ReadSymbol` calls are served without a wire round trip:

```go
entries, err := c.ListSymbols()
for _, e := range entries {
    fmt.Printf("%s %s size=%d\n", e.Name, e.Type, e.Size)
}
```

`ListDataTypes` does the same for the named PLC data types (structs,
enums, arrays) served via 0xF00E/0xF00F, reading large blobs in chunks;
servers without a type registry return no entries:

```go
types, err := c.ListDataTypes()
```

Server-side, the table is built with `s.AddSymbol(...)` /
`s.AddReflectSymbol(...)` (register straight from a Go type) and named
types with `s.AddDataType(...)` — see [server/README.md](server/README.md).

### router (AMS router CLI)

`cmd/ads-router` is the standalone router binary. Full console help —
CLI flags, the complete config schema (listener, Secure ADS TLS block,
`RemoteConnections` routes) and examples — is built in:

```bash
router -h        # or /h, -help, /help, help
router -config /etc/ads/router.json -log -4   # debug frames
```

Without `-config`, a missing `./config.json` runs zero-config
(plain AMS on port 48898, broadcast search on UDP 48899, no routes);
an explicitly named file must exist or the router prints the error plus
help and exits. The config format is documented in
[router/README.md](router/README.md).

## Testing

```bash
go test -race -count=1 ./...           # full Go suite (the correctness gate)
go test -tags cxx ./internal/integration/...    # C++ AdsLib + AdsTool harnesses
staticcheck ./...                      # static analysis (CI runs it on Linux)
golangci-lint run                      # lint gate (CI runs it on Linux)
```

The `cmd/` tools are separate Go modules, so CI runs the same gate
(vet, build, lint, tests) inside each one as well.

CI fails the run if a C++ harness test skips — a green suite means the
Beckhoff clients really ran. Details:
[internal/integration/README.md](internal/integration/README.md).

## Help

- **Wire-level questions** ("does my frame match TwinCAT?") — the
  [integration harness](internal/integration/README.md) drives the Go stack with
  Beckhoff's real clients; run it and compare.
- **Debugging a live PLC** — the [`realtc` suite](internal/integration/README.md)
  drives a real TwinCAT system.
- **Protocol details** — the [ads package](ads/) owns the wire format;
  router TLS is documented in [router/README.md](router/README.md).
- Something looks wrong? Open an issue on
  [GitHub](https://github.com/PeterZerlauth/TwinCAT).

## Documentation

| Document | What's in it |
|---|---|
| [router/README.md](router/README.md) | Router public API + config format |
| [client/README.md](client/README.md) | Client public API reference |
| [server/README.md](server/README.md) | Server public API reference |
| [internal/integration/README.md](internal/integration/README.md) | C++ AdsLib/AdsTool harnesses + live-PLC test suite |
| [ads/roadmap.md](ads/roadmap.md) | Protocol-package roadmap + resolved issues |

## Authors

- **Peter Zerlauth** — project owner and maintainer.

The implementation itself was written by an AI coding agent (OpenCode)
working under Peter's direction — the commit history shows the split.

## Version History

### Unreleased (2026-12-29)

- Repository layout: `third_party/`, `tools/`, the integration
  harnesses and the Makefile live under `internal/`; the library
  packages (`ads/`, `client/`, `router/`, `server/`, `logging/`),
  `cmd/` and the root docs stay at the top level.
- Router answers ADS broadcast search on UDP :48899 (discovery and
  ADDROUTE share one socket; `cmd/ads-router` enables it by default).
- `cmd/amsudp`: router UDP diagnostic (SERVERINFO/ADDROUTE) over
  connected sockets, where unconnected-reply traffic is dropped.
- README: protocol-logging, RPC and symbol-listing guides.
- Zero-allocation `Into` read/write family (`ReadByNameInto`,
  `ReadByHandleInto`, `ReadWriteInto`).
- Go type-system reflection codec: register symbols straight from a Go type
  (`AddReflectSymbol`), with live pointer binding.
- Protocol logging migrated to `slog.Level`: loggers are silent by
  default; `Logging(slog.LevelDebug)` (or `router -log -4`) turns
  frame logging on.
- RPC registration consolidated onto `RegisterRpc`; docs refresh.

### v0.5.0-pre-release-2026-12-23

- First public pre-release: the Go-vs-AdsLib-vs-C# benchmark harness with
  full results, plus the complete documentation set.

Full history: the [commit log](https://github.com/PeterZerlauth/TwinCAT/commits/main).

## License

MIT — see [LICENSE](LICENSE). The vendored C++ reference under
`internal/third_party/ADS/` remains under its own MIT license (Beckhoff Automation
GmbH & Co. KG) and keeps its original notice.

## Acknowledgments

- **Beckhoff Automation GmbH & Co. KG** for the ADS protocol and the C++
  AdsLib reference implementation (vendored under `internal/third_party/ADS/` as a
  git submodule) — used for wire-parity verification.