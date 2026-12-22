# TwinCAT ADS in Go

A Go implementation of the Beckhoff **ADS** (Automation Device Specification)
protocol: an AMS router, an ADS server with a symbol table, and a synchronous
ADS client — plus the vendored C++ [AdsLib](third_party/ADS/) reference used for interop
testing. Standard library only; no external dependencies.

Module: `github.com/PeterZerlauth/TwinCAT` (Go 1.27+).

## Layout

| Path            | Contents                                                              |
|-----------------|-----------------------------------------------------------------------|
| `ads/`          | Wire protocol: frames, headers, NetId/Addr, commands, symbol entries, errors |
| `router/`       | AMS router (TCP :48898): connections, client-port allocation, server registration, JSON-configured remote routes |
| `server/`       | ADS server: symbol table, request handlers, device notifications, `Start`/`Stop` lifecycle facade |
| `client/`       | Synchronous blocking client: dial, port handling, target binding (`Connect`), read/write/state/device-info/symbol/notification APIs |
| `cmd/adsrouter` | Router binary (`-config config.json`)                                  |
| `cmd/adsserver` | Demo server binary (`-port`, `-name`; sample symbol table)             |
| `cmd/adsclient` | CLI client (`-port`; subcommands `read write info list state setstate deviceinfo`) |
| `integration/`  | Interop tests: Go↔Go round-trips and C++ AdsLib client/server harnesses |
| `third_party/ADS/` | Vendored Beckhoff AdsLib (C++, MIT) — the client-side reference; not built by default |

## Quickstart

Start a router, a demo server, and talk to it (three terminals):

```bash
cp config.json.example config.json   # edit NetId / RemoteConnections as needed
go run ./cmd/adsrouter -config config.json
go run ./cmd/adsserver -port 26000
go run ./cmd/adsclient -port 26000 list
go run ./cmd/adsclient -port 26000 read MAIN.byByte
go run ./cmd/adsclient -port 26000 write MAIN.iInt -7
```

`cmd/adsclient` dials the router on `127.0.0.1:48898` with a 5 s per-request
timeout (like the C++ AdsLib default); `-port` selects the target AMS port
(851 is the TwinCAT 3 PLC runtime, the Go demo server defaults to 26000).

The demo server registers these sample symbols (all writable):

| Symbol         | Type | Value |
|----------------|------|-------|
| `MAIN.byByte`  | BYTE | 42    |
| `MAIN.byWord`  | WORD | 0x0102 |
| `MAIN.dwDWord` | DWORD | 1000 |
| `MAIN.iInt`    | INT  | -7    |
| `MAIN.rReal`   | REAL | 3.5   |
| `MAIN.bBool`   | BOOL | true  |

Router configuration is a JSON file (`config.json.example`):

```json
{
  "AmsRouter": {
    "Name": "MyLocalSystem",
    "NetId": "192.168.1.20.1.1",
    "TcpPort": 48898,
    "RemoteConnections": [
      { "Name": "RemoteSystem1", "Address": "RemoteSystem1", "NetId": "192.168.1.21.1.1", "Type": "TCP_IP" }
    ]
  }
}
```

## Library usage

```go
c, err := client.NewClient() // router on 127.0.0.1:48898, 5s timeout
if err != nil {
    log.Fatal(err)
}
defer c.Close()

// The client is target-bound: Connect names the device every operation
// addresses (the router's NetId + the device's AMS port).
err = c.Connect("192.168.1.20.1.1", 26000)

v, err := c.Read("MAIN.rReal")      // any: float32, int16, ...
err = c.Write("MAIN.iInt", int16(-7))
```

Other entry points: `client.Dial` / `DialTimeout` (remote router or custom
timeout), the raw group/offset and name/handle variants (`ReadRaw`,
`ReadByHandle`, `ReadByName`, `WriteRaw`, `WriteByHandle`,
`WriteByName`), `GetState`/`SetState` (with an optional write-control data
buffer), `DownloadSymbols` (client-side symbol registration via 0xF00A),
`Timeout`/`SetTimeout` (per-request deadline), `ReadDeviceInfo`,
`GetHandle`/`ReleaseHandle`/`ListSymbols`/`SymbolInfo`, and device
notifications (`Notifications`/`DelNotification`).

## Server features

- **Services:** READ (0x02), WRITE (0x03), READ_WRITE (0x09), READ_STATE
  (0x04), WRITE_CONTROL (0x05), READ_DEVICE_INFO (0x01).
- **Symbol index groups:** 0xF003 (handle by name), 0xF004 (value by name),
  0xF005 (value by handle), 0xF006 (release handle), 0xF007 (info by name),
  0xF008 (symbol version), 0xF009 (info by name, extended), 0xF00A (symbol
  download), 0xF00B (symbol upload), 0xF00C (upload info), 0xF100 (device
  data) — the full 0xF003–0xF00C parity range.
- **System service:** index group 240 (`SYSTEMSERVICE_SYSSERV_STATE`) returns
  the packed 16-byte `AdsSysServState` (state + restart counter), and a
  `WRITE_CONTROL(ADSSTATE_RECONFIG)` restarts the device (counter bumps,
  state lands in CONFIG) — the contract `SysServAccess::Reconfig` and
  `adstool sysserv reconfig` drive.
- **Device notifications:** ADD/DEL/push (0x06/0x07/0x08) for symbol-watch
  changes, server side.
- **Lifecycle:** `Start`/`Stop` facade (`server/lifecycle.go`) that dials the
  router, registers, and serves — or bring your own `net.Conn` with
  `Register` + `Serve`.

## Documentation

- `roadmap.md` — master plan, milestones, and current priorities.
- `ads/roadmap.md`, `router/roadmap.md`, `server/roadmap.md`,
  `client/roadmap.md` — per-package design and status.
- `GO-PORT-ANALYSIS.md` — analysis of the C++ AdsLib and the Go port
  (wire formats §15, RPC investigation §16, porting status §17).
- `Task.md` — backlog picked up by an hourly automation watcher.

## Development

```bash
gofmt -l .
go vet ./...
go test -race -count=1 ./...
```

C++ interop tests (`integration/server`, `integration/router`,
`integration/client`) skip unless the harness binaries are built first:
`integration/server/cxx/build.sh` and `integration/router/cxx/build.sh`
build against the vendored AdsLib (C++ toolchain required); the
`integration/client` harness reuses the router's standalone mock_server and
needs nothing but `g++` (`integration/client/cxx/build.sh`).

`third_party/ADS/` is the vendored Beckhoff AdsLib source (MIT licensed), kept as the
protocol reference; it is not part of the Go build.