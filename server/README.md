# `server` — in-memory ADS server

A dependency-free Go ADS server with an in-memory symbol table: you add
symbols in Go, and any ADS client can read and write them. The server serves
the full AdsLib command set, device notifications, RPC methods, an optional
jailed file service, and handler override hooks.

Design rationale and history live in [roadmap.md](roadmap.md); this file
documents the public API.

## Quick start

```go
s := server.NewServer("MyServer", 26000) // AMS port to register
defer s.Stop()

s.AddSymbol("MAIN.byByte", ads.DTByte, []byte{0})
s.AddSymbol("MAIN.iInt", ads.DTDInt, []byte{0, 0, 0, 0})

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
example lives in `cmd/adsserver`.

## Lifecycle

| Method | Description |
|---|---|
| `NewServer(name string, port uint16) *Server` | Server in CONFIG state with an empty table. |
| `Start() error` | Register on the default router and serve. |
| `StartWithRouter(routerAddr string) error` | Same, against an explicit router address. |
| `Stop()` | Requested-stop flag; consumed at `Start` entry or unblocks a running serve. |
| `Register(conn net.Conn) error` | Router registration handshake on an existing conn. |
| `Serve(conn net.Conn) error` | Serve the ADS frame loop on an established conn. |
| `HandleFrame(src ads.Addr, hdr ads.Header, payload []byte) (ads.Header, []byte, error)` | Pure frame dispatch — no I/O; the routing core. |
| `Name() string` / `State() State` | Server name; current ADS + device state. |

## Symbols

| Method | Description |
|---|---|
| `AddSymbol(name string, dataType uint32, value any) error` | Writable symbol; `[]byte` is the raw image, else encoded by type. |
| `AddReadOnlySymbol(name string, dataType uint32, value any) error` | Rejects WRITE/WRITE_CONTROL. |
| `AddSymbolWithTypeName(name, dataType uint32, typeName string, value any) error` | Explicit PLC type name (e.g. enums). |
| `AddReflectSymbol(name string, value any) error` | Wire layout from the value's Go type; a pointer source binds the value live (reads encode from, writes decode into it). |
| `AddReadOnlyReflectSymbol(name string, value any) error` | Reflect symbol, write-protected. |
| `AddStringSymbol(name string, size int, value string) error` | STRING buffer (+ read-only variant). |
| `AddWStringSymbol(name string, size int, value string) error` | WSTRING buffer (UTF-16, size even ≥ 2; + read-only variant). |
| `AddEnumSymbol(name, typeName string, baseDT uint32, value any) error` | Enum-typed symbol with an explicit PLC type name. |
| `AddStructSymbol(name string, fields ...ads.StructField) error` | Struct BIGTYPE (+ read-only variant). |
| `AddArraySymbol(name string, dataType uint32, values []any) error` | Fixed-size array BIGTYPE (+ read-only variant). |
| `Table() *SymbolTable` | The backing table: `Add`, `Get`, `Set`, `ReadWrite`, `UploadInfo`, `UploadBlob`, `Download`, `InfoByName`. |
| `Symbols() map[string]Symbol` | Deep-cloned snapshot of the table (name → symbol). |

Duplicates are rejected. `Set`/`Get` access values by name; `Set` on a
symbol with live notifications pushes the new value to ONCHA subscribers.
Pointer-bound reflect symbols stay live: reads re-encode from the Go
value and writes decode into it (the owner synchronizes their own
concurrent access); symbol download rejects redeclaring them.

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
reflects over `fn`'s signature to build a 0xF00E declaration; clients invoke
it with `Client.InvokeRpc`. Supported parameter types are ADS scalars and
fixed char arrays (bare `string`/`[]byte` are not registerable).

## Device notifications

Clients register ADD/DEL notifications (SERVERCYCLE or SERVERONCHA mode)
and receive pushes on the notification connection. SERVERONCHA baselines and
pushes are driven by writes to the named symbol; SERVERCYCLE samples on a
ticker. Teardown on `Stop`/serve exit.

## File service and processes

| Method | Description |
|---|---|
| `SetFileRoot(dir string) error` | Jail the file service (groups 120–133) to `dir`; disabled until set. Paths escaping the root are rejected. |
| `SetProcessSpawning(enabled bool)` | Gate for STARTPROCESS (500) / SETNUMPROC (1200); default off. |
| `SharedCores() uint32` | Shared-core count currently set for SETNUMPROC. |

## Protocol logging

`Logging(on bool)` toggles this server's protocol logging; **off by
default**. When on, every inbound request frame prints to stderr with a
`[dispatch]` prefix (source NetId:port, command, payload length) —
`dispatch` is the single point both `Serve` and `HandleFrame` route
through, so both entry points are covered. Debugging aid only (console,
no file logging); call sites are guarded by `Enabled()`, so the hot path
stays allocation-free while off. The server's logger is independent of
the client's and router's.

## Command coverage

READ / WRITE / READ_WRITE / READ_STATE / WRITE_CONTROL / READ_DEVICE_INFO;
symbol groups 0xF003–0xF00C (handle, name/value, info, version, download,
upload); RPC 0xF00D/0xF00E; device data 0xF100; system service state 240;
file service 120–133; process groups 500/1200.

---

*Part of [TwinCAT / ADS in Go](../README.md) · © Peter Zerlauth · GPL-3.0 — see [LICENSE](../LICENSE) · [CHANGELOG](../CHANGELOG.md)*
