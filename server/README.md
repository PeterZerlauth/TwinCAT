# `server` — in-memory ADS server

Add symbols in Go, and any ADS client — Beckhoff's tools, AdsLib code, or
this repo's [client](../client/README.md) — can read and write them.

## Description

A dependency-free Go ADS server with an in-memory symbol table. It serves
the full AdsLib command set, device notifications, RPC methods, an optional
jailed file service, and handler override hooks — enough to stand in for a
small PLC runtime or to expose a Go program as an ADS device.

Design rationale and history live in the [root README](../../README.md); this
file documents the public API.

## Getting Started

### Dependencies

- Go 1.27+ — standard library only, no external dependencies, no CGO.
- A reachable TwinCAT router (TCP :48898) to register on.

### Installing

```bash
go get github.com/PeterZerlauth/TwinCAT
```

Then `import "github.com/PeterZerlauth/TwinCAT/server"`.

### Executing program

```go
s := server.NewServer("MyServer", 26000) // AMS port to register
defer s.Stop()

s.AddSymbol("MAIN.byByte", symbol.BYTE, []byte{0})
s.AddSymbol("MAIN.iInt", symbol.DINT, []byte{0, 0, 0, 0})

if err := s.Start(); err != nil { // registers on 127.0.0.1:48898
    log.Fatal(err)
}
// blocks serving until Stop
```

`Start` does three things, in order: it dials the local router
(`127.0.0.1:48898`, 5s dial / 10s registration timeouts), registers the
server's AMS port — on success the device flips from CONFIG to RUN — and
then serves the connection. It **blocks** until `Stop` closes the conn or
the conn dies. After `Stop`, a `Start` returns an error wrapping
`net.ErrClosed`; a `Stop` that races ahead of any `Start` is consumed at
`Start` entry, so a stale shutdown cannot wedge startup.

The symbol table is mutex-guarded and hands out deep copies, so
`AddSymbol`/`Set` are safe to call while the server serves (e.g. from a
control loop). `AddSymbol` rejects a value whose length does not match
the data type (`ErrDeviceInvalidParam`) and duplicate names
(`ErrDeviceExists`); handles are assigned in insertion order, 1-based.

Use `StartWithRouter("host:port")` for a router elsewhere (the address is
the router's, not the server's own port). To embed the server in your own
listener — TLS, unix socket, an accepted conn — use `Register(conn)` +
`Serve(conn)`, or `HandleFrame` for a single frame exchange. A runnable
example lives in `cmd/ads-server`.

## Lifecycle

| Method | Description |
|---|---|
| `NewServer(name string, port uint16) *Server` | Server in CONFIG state with an empty table. |
| `Start() error` | Register on the default router and serve. |
| `StartWithRouter(routerAddr string) error` | Same, against an explicit router address. |
| `Stop()` | Requested-stop flag; consumed at `Start` entry or unblocks a running serve. |
| `Register(conn net.Conn) error` | Router registration handshake on an existing conn. |
| `Serve(conn net.Conn) error` | Serve the ADS frame loop on an established conn. |
| `HandleFrame(src ads.Address, hdr ads.Header, payload []byte) (ads.Header, []byte, error)` | Pure frame dispatch — no I/O; the routing core. |
| `Name() string` / `State() State` | Server name; current ADS + device state. |

## Symbols

| Method | Description |
|---|---|
| `AddSymbol(name string, dataType uint32, value any) error` | Writable symbol; `[]byte` is the raw image, else encoded by type. |
| `AddReadOnlySymbol(name string, dataType uint32, value any) error` | Rejects WRITE/WRITE_CONTROL. |
| `AddSymbolWithTypeName(name, dataType uint32, typeName string, value any) error` | Explicit PLC type name (e.g. enums). |
| `AddReflectSymbol(name string, value any) error` | Wire layout from the value's Go type under the table's pack mode (captured at Add time); a pointer source binds the value live (reads encode from, writes decode into it). |
| `AddReadOnlyReflectSymbol(name string, value any) error` | Reflect symbol, write-protected. |
| `AddStringSymbol(name string, size int, value string) error` | STRING buffer (+ read-only variant). |
| `AddWStringSymbol(name string, size int, value string) error` | WSTRING buffer (UTF-16, size even ≥ 2; + read-only variant). |
| `AddEnumSymbol(name, typeName string, baseDT uint32, value any) error` | Enum-typed symbol with an explicit PLC type name. |
| `AddDataType(entry symbol.DataTypeEntry) error` | Named PLC data type for the upload registry (0xF00E/0xF00F); duplicates rejected. |
| `AddStructSymbol(name string, fields ...symbol.StructField) error` | Struct BIGTYPE, TC3 default member alignment; fields may nest (`symbol.NestedStructField`) or carry a raw sub-image (`symbol.RawStructField`) (+ read-only variant). |
| `AddStructSymbolWithTypeName(name, typeName string, fields ...symbol.StructField) error` | Struct symbol whose upload carries its PLC type name — the 0xF00E registry key `client.ReadStructAuto` decodes with. |
| `AddArraySymbol(name string, dataType uint32, values []any) error` | Fixed-size array BIGTYPE (+ read-only variant). |
| `SetAttributes(name string, attrs []symbol.DataTypeAttribute) error` | Set/clear a symbol's PLC attributes (served in the upload blob; name/value ≤ 255 bytes). |
| `Table() *SymbolTable` | The backing table: `Add`, `Get`, `Set`, `ReadWrite`, `SetAttributes`, `UploadInfo`, `UploadBlob`, `Download`, `InfoByName`. |
| `Symbols() map[string]Symbol` | Deep-cloned snapshot of the table (name → symbol). |

Duplicates are rejected. `Set`/`Get` access values by name; `Set` on a
symbol with live notifications pushes the new value to ONCHA subscribers.
Pointer-bound reflect symbols stay live: reads re-encode from the Go
value and writes decode into it (the owner synchronizes their own
concurrent access); symbol download rejects redeclaring them.
`SetAttributes` attaches PLC attributes (the C# `symbol.Attributes`
equivalent — e.g. `const_runtime_replaced`, `TcContextName`) that the
0xF00C upload serves per symbol.

## State

| Method | Description |
|---|---|
| `SetState(adsState, devState uint16) error` | Device state; both values must be < 20. |
| `Reconfig(devState uint16) error` | ADS RECONFIG: back to CONFIG, restart counter++. |

## Handler hooks

Set before `Start`; a non-nil hook fully takes over the matching command.
Raw hooks see only indexGroup/offset; symbolic hooks receive the symbol name
and serve value-by-name requests only (built-in shapes stay for other
name-based groups).

| Field | Signature |
|---|---|
| `OnRead` | `func(indexGroup, indexOffset uint, length int) ([]byte, error)` |
| `OnWrite` | `func(indexGroup, indexOffset uint, data []byte) error` |
| `OnReadWrite` | `func(indexGroup, indexOffset uint, readSize int, writeData []byte) ([]byte, error)` |
| `OnReadBySymbol` / `OnWriteBySymbol` / `OnReadWriteBySymbol` | Same shapes, keyed by symbol name. |

## RPC methods

`RegisterRpc(s *Server, symbolPath, methodName string, fn any) error`
reflects over `fn`'s signature to build a 0xF012 declaration; clients invoke
it with `Client.InvokeRpc`. Supported parameter types are ADS scalars and
fixed char arrays (bare `string`/`[]byte` are not registerable).

## Device notifications

Clients register ADD/DEL notifications (SERVERCYCLE or SERVERONCHA mode)
and receive pushes on the notification connection. SERVERONCHA baselines and
pushes are driven by writes to the named symbol; SERVERCYCLE samples on a
ticker. Notifications also work on **raw index groups** (any IGroup/IOffset
the server can read — built-in groups or OnRead-hook-served ones); writes
through hooks, READ_WRITE, Reconfig and SetState trigger ONCHA re-reads.
Symbol ONCHA watches stay purely event-driven (no sampling ticker).
Teardown on `Stop`/serve exit.

## File service and processes

| Method | Description |
|---|---|
| `SetFileRoot(dir string) error` | Jail the file service (groups 120–133) to `dir`; disabled until set. Paths escaping the root are rejected. |
| `SetProcessSpawning(enabled bool)` | Gate for STARTPROCESS (500) / SETNUMPROC (1200); default off. |
| `SharedCores() uint32` | Shared-core count currently set for SETNUMPROC. |

## Protocol logging

`Logging(level slog.Level)` sets this server's protocol log level;
**Error by default** (the server emits nothing at Error, so it is
silent) — only levels below Info print, so
`Logging(slog.LevelDebug)` turns frame logging on. When on, every
inbound request frame prints to stderr with a `[dispatch]` prefix
(source NetId:port, command, payload length) —
`dispatch` is the single point both `Serve` and `HandleFrame` route
through, so both entry points are covered. Debugging aid only (console,
no file logging); call sites are guarded by `Enabled()`, so the hot path
stays allocation-free while off. The server's logger is independent of
the client's and router's.

## Command coverage

READ / WRITE / READ_WRITE / READ_STATE / WRITE_CONTROL / READ_DEVICE_INFO;
symbol groups 0xF003–0xF00C (handle, name/value, info, version, download,
upload); RPC 0xF011/0xF012; device data 0xF100; system service state 240;
file service 120–133; process groups 500/1200.

## Help

- **Registration fails** — check the router is up on :48898 and the
  NetId/port pair is right; enable protocol logging
  (`Logging(slog.LevelDebug)`) to
  watch the handshake.
- **Wire-level questions** — the [integration harness](../integration/README.md)
  drives this server with Beckhoff's C++ AdsLib client and `adstool`.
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