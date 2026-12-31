# `client` — synchronous ADS client

A dependency-free Go client for the Beckhoff ADS protocol: one `Connect`,
typed reads and writes, notifications, RPC — no external dependencies.

## Description

The client mirrors the blocking style of Beckhoff's C++ AdsLib
`AdsSyncApi`: one client is bound to **one target device**, and **one
request is outstanding at a time** (concurrent callers serialize on an
internal mutex). That keeps the API simple and the wire behavior identical
to AdsLib — for parallel throughput, use one client per target/connection.

Design rationale and history live in the [root README](../../README.md); this
file documents the public API.

## Getting Started

### Dependencies

- Go 1.27+ — standard library only, no external dependencies, no CGO.
- A reachable TwinCAT router (TCP :48898) and a target device (a TwinCAT
  PLC or this repo's [server](../server/README.md)).

### Installing

```bash
go get github.com/PeterZerlauth/TwinCAT
```

Then `import "github.com/PeterZerlauth/TwinCAT/client"`.

### Executing program

```go
c := client.NewClient()
defer c.Close()

// Bind the target device; dials the local router (127.0.0.1:48898) lazily.
if err := c.Connect("127.0.0.1.1.1", 26000); err != nil {
    log.Fatal(err)
}

v, err := c.ReadAny("MAIN.byByte")        // typed read → native Go value
err = c.WriteAny("MAIN.byByte", uint8(42)) // typed write
```

## Connection lifecycle

| Method | Description |
|---|---|
| `NewClient() *Client` | Unconnected client; `Connect` dials the router lazily. |
| `Dial(gateway string) (*Client, error)` | Dial router + open AMS port up front. |
| `DialTimeout(gateway string, d time.Duration) (*Client, error)` | `Dial` with an explicit initial per-request timeout. |
| `Connect(netId string, port uint16) error` | Bind the target device. Re-`Connect` switches targets and drops the symbol/handle caches and live notifications. |
| `LocalAddress() ads.Address` | The client's own AMS address as the router sees it: NetId plus allocated port (zero before the router handshake). |
| `Close() error` | Close the connection; fails in-flight and future requests. Safe to call repeatedly. |
| `Timeout() time.Duration` | Current per-request deadline. |
| `SetTimeout(d time.Duration) error` | Change the deadline for later requests; must be positive. |

Defaults: router `127.0.0.1:48898` (`ads.DefaultRouterPort`), per-request
timeout `ads.DefaultTimeout` (5 s).

## Typed symbol I/O

| Method | Description |
|---|---|
| `ReadAny(name string) (any, error)` | Read a symbol by name; resolves handle + data type via the symbol-info cache. |
| `WriteAny(name string, v any) error` | Write a symbol by name, encoded by the symbol's ADS type. |
| `ReadValue[T any](c *Client, name string) (T, error)` | Generic typed read (`value.go`). |
| `WriteValue[T any](c *Client, name string, v T) error` | Generic typed write. |
| `ReadArray(name string, elemDT uint32) ([]any, error)` | Read a fixed-size array element-wise. |
| `WriteArray(name string, elemDT uint32, values []any) error` | Write a fixed-size array. |
| `ReadStruct(name string, fields ...symbol.StructField) ([]any, error)` | Read a BIGTYPE struct as positional members under the client's pack mode; fields may nest (`symbol.NestedStructField`) or carry a raw sub-image. |
| `WriteStruct(name string, fields ...symbol.StructField) error` | Write a BIGTYPE struct (same layout and nesting). |
| `ReadStructAuto(name string) ([]StructMember, error)` | Decode a struct from the server's 0xF00E data type registry — no positional field spec; nested members are `[]StructMember`. |
| `WriteStructAuto(name string, members []StructMember) error` | Encode members onto the registry layout by name and write the whole image; every other byte — unmentioned members, padding, a function block's implicit prologue — is written as zero. |
| `SetPackMode(layout symbol.StructLayout)` | Set the layout `ReadStruct`/`WriteStruct` use; default `LayoutAligned` (TC3), `LayoutPacked` for pack_mode '0'/'1' DUTs. |
| `ReadReflect(name string, ptr any) error` | Read into a Go value (non-nil pointer) under the client's pack mode; the symbol's type and size must match the target's layout. |
| `WriteReflect(name string, value any) error` | Write a Go value (pointer or plain); encoded by its type's layout under the client's pack mode. |

`ReadValue`/`WriteValue` accept the 11 scalar Go types (bool, int/uint 8–64,
float32/64) plus `string` (mapped to NUL-terminated STRING/WSTRING buffers);
the symbol's ADS type and wire size are verified to match `T` before any
traffic. Structs are not supported there — use `ReadStruct`/`WriteStruct`,
or `ReadReflect`/`WriteReflect` to move whole Go types across the wire.
They are package-level functions rather than methods because Go does not
allow type parameters on methods (same shape as `binary.Read`).
Structs default to the TC3-aligned layout; a `pack_mode` '0'/'1' DUT needs
`SetPackMode(symbol.LayoutPacked)`. `ReadStructAuto`/`WriteStructAuto` follow
the server's 0xF00E data type registry instead, so alignment and padding
come from the PLC's own layout rather than being recomputed. Note that
`WriteStructAuto` zero-fills every byte it does not name — on a real PLC
that includes a function block's implicit prologue, so writing FB members
can clobber the instance.

## Raw and handle-based I/O

| Method | Description |
|---|---|
| `Read(indexGroup, indexOffset, size uint32) ([]byte, error)` | Raw read from any index group/offset. |
| `Write(indexGroup, indexOffset uint32, data []byte) error` | Raw write. |
| `ReadByHandle(handle uint32, size uint32) ([]byte, error)` | Read via symbol handle (`IGrpSymValByHnd`). |
| `WriteByHandle(handle uint32, data []byte) error` | Write via symbol handle. |
| `ReadByName(name string, size uint32) ([]byte, error)` | Read by name (`IGrpSymValByName`). |
| `WriteByName(name string, data []byte) error` | Write by name; resolves the handle first. |
| `ReadWrite(group, offset, readSize uint32, writeData []byte) ([]byte, error)` | Atomic read+write in one round trip (CmdReadWrite 0x09); returns the read data. |
| `ReadWriteByHandle(handle, readSize uint32, writeData []byte) ([]byte, error)` | Atomic read+write via symbol handle. |
| `ReadByHandleInto(handle uint32, buf []byte) (int, error)` | Read via handle into `buf`. |
| `ReadByNameInto(name string, buf []byte) (int, error)` | Read by name into `buf`. |
| `ReadWriteInto(group, offset uint32, writeData, buf []byte) (int, error)` | Atomic read+write; decodes the read-back into `buf` (read size = `len(buf)`). |
| `ReadWriteByHandleInto(handle uint32, writeData, buf []byte) (int, error)` | Atomic read+write via symbol handle; decodes the read-back into `buf`. |

The `…Into` variants decode the response payload directly into the
caller's buffer, so a read adds no per-response allocation — use them
for large or hot reads with a reusable buffer. Only `buf[:n]` is valid;
the server may return fewer bytes than requested (for the read/write
pair, `n` counts the read-back bytes).

## Symbol table access

| Method | Description |
|---|---|
| `CreateHandle(name string) (uint32, error)` | Resolve a symbol name to a handle. |
| `DeleteHandle(handle uint32) error` | Release a handle. |
| `ListSymbols() ([]symbol.SymbolEntry, error)` | Upload the server's full symbol table. |
| `ReadSymbol(name string) (symbol.SymbolEntry, error)` | One symbol's type/size/flags/attributes. |
| `DownloadSymbols(entries []symbol.SymbolEntry) error` | Client-side symbol download (0xF00A); clears the caches on success. |
| `DataTypes() ([]uint32, error)` | Data types the server supports. |
| `ListDataTypes() ([]symbol.DataTypeEntry, error)` | The server's named PLC data types (0xF00E blob; upload info via 0xF00F with 0xF00C fallback). |

Handles are cached per connection (mirroring `AdsVariable<T>`) and dropped on
`Connect`, `DownloadSymbols`, and `Close`.

## State, device info, notifications

| Method | Description |
|---|---|
| `ReadState() (State, error)` | `{AdsState, DevState uint16}` via CmdReadState. |
| `WriteControl(adsState, devState uint16, data []byte) error` | CmdWriteControl; a non-zero payload Result fails. |
| `Reconfig(timeout time.Duration) error` | Restart the device (ADS RECONFIG) and poll until it reports CONFIG with a bumped restart counter; mirrors `SysServAccess::Reconfig`. |
| `ReadDeviceInfo() (DeviceInfo, error)` | `{Name string; Version, Revision uint8; Build uint16}`. |
| `AddNotification(name string, mode ads.TransMode, cycleTime time.Duration) (uint32, <-chan ads.Sample, error)` | Register a device notification; returns the handle and a sample channel. |
| `AddNotificationByIndex(indexGroup, indexOffset, size uint32, mode ads.TransMode, cycleTime time.Duration) (uint32, <-chan ads.Sample, error)` | Register a notification on a raw index group (any readable IGroup/IOffset), not just symbols. |
| `DeleteNotification(handle uint32) error` | Cancel a notification. |

Transmission modes are the `ads.TransMode` enum: `ads.TransServerCycle`
(3, periodic) and `ads.TransServerOnCha` (4, on change) are the
server-driven modes; see `ads/cmd.go` for the full list. Samples carry
`{Timestamp, Handle, Value}`; a slow consumer never blocks the reader —
overflow drops the oldest undelivered sample. `Close` closes every live
channel; cancelling server-side requires `DeleteNotification` before
closing.

`Reconfig` mirrors the C++ `SysServAccess::Reconfig`: it reads the
packed sysServ state (0xF010), writes `ADSSTATE_RECONFIG` with the
current device state, then polls until the restart counter (bits 8..11
of the flags field) changed and the device reports CONFIG.
Connection-level write failures are tolerated — a restarting device may
drop them — while device errors propagate. `timeout` must be positive;
expiry returns `ads.ErrDeviceTimeout`.

## RPC methods

```go
type sumIn struct{ A, B int32 }
type sumOut struct{ Ret int32 }

var in = sumIn{A: 3, B: 4}
var out sumOut
err := c.InvokeRpc("MAIN.plcInstance", "Sum", &in, &out)
```

`InvokeRpc(symbolPath, methodName string, in, out any) error` invokes a method
on the RPC object at `symbolPath`; declarations are learned via 0xF012 and
cached, the call rides 0xF011. `in` and `out` are pointers to structs whose
fields map positionally onto the declared parameters — the first `out` field
receives the return value when the method declares one, the rest are the OUT
parameters. Pass `nil` (or a nil pointer) for a side that declares nothing.

Field types must match the declaration: Go scalars (named types convert to
their base), `string` for STRING/WSTRING (or exact-size `[N]byte` /
`[N]uint16` char arrays), and `[]byte` for BIGTYPE. All validation happens
before any wire traffic, so shape errors cost no round trips. Server side
pairs with `server.RegisterRpc`.

### TwinCAT 3 PLC method calls

`InvokeRpcMethod(symbolPath, methodName string, in, out any) error` calls a
method on a **real TwinCAT 3 PLC** — the mechanism TC3 actually exposes.
(`InvokeRpc`'s 0xF011/0xF012 pair is this stack's Go-server convention;
TC3 assigns those index groups to symbol download and DT upload.) The
method handle comes from `CreateHandle("<symbolPath>#<methodName>")`, the
call is one CmdReadWrite on 0xF005 carrying the raw concatenated IN
parameter images, and the response carries the return-value image; the
handle is released automatically. Methods must carry
`{attribute 'TcRpcEnable'}` in the PLC project. Same struct-field rules as
`InvokeRpc`; `[N]byte` / `[N]uint16` fields carry STRING/WSTRING
parameters (NUL-terminated).

## File service

| Method | Description |
|---|---|
| `OpenFile(path string, flags ads.FOpenFlags) (*File, error)` | Open a file on the server's file service (jailed to the server's root). |
| `DeleteFile(path string, flags ads.FOpenFlags) error` | Delete a file. |
| `RenameFile(source, destination string, flags ads.FOpenFlags) error` | Rename/move. |
| `FindFirst(path string) (ads.FileFindData, error)` | First directory entry. |
| `FindNext(cursor uint32) (ads.FileFindData, error)` | Next entry by cursor. |
| `Find(basePath string, maxdepth uint, fn func(FindEntry) error) error` | Breadth-first tree walk. |

`*File` offers `Read(size uint32) ([]byte, error)`,
`Write(data []byte) error` and `Close() error`.

## Process control (server-side opt-in)

| Method | Description |
|---|---|
| `StartProcess(application, directory, commandline string, hidden bool) error` | Spawn a process (index group 500); the server must enable process spawning. |
| `SetNumProc(sharedCores uint32) error` | Set the number of PLC runtime processes (group 1200). |

## TwinCAT system services (rtime, license, EtherCAT, dc-diag, PCI)

Typed methods for the real-time and system index groups the C++
`AdsLib` exposes through `RTimeAccess`, `LicenseAccess`,
`ECatAccess`/`ECatMasterAccess`, `MasterDcStatAccess`, and
`RouterAccess::PciScan`.

| Method | Description |
|---|---|
| `ReadRTimeCpuSettings() (RTimeCpuSettings, error)` | CPU configuration: Windows/RT core split, affinity mask, CPU type/family/frequency (group 1, offset 0xd). |
| `ReadRTimeLatency(indexOffset uint32, cpuID uint32) (RTimeCpuLatency, error)` | One core's latency triple (current/maximum ns + limit); `RTimeOffLatencyRead` reports, `RTimeOffLatencyReset` zeroes the maximum (offset 0x2/0xb, atomic read+write). |
| `SetSharedCores(sharedCores uint32) error` | Reconfigure the core split; reports `ads.ErrDeviceExists` when the configuration is unchanged, else writes group 1200 (like the C++ `SetSharedCores`, but against the connected target). |
| `LicensePlatformID() (uint16, error)` / `LicenseSystemID() ([16]byte, error)` / `LicenseVolumeNo() (uint32, error)` | License platform info (group 0x01010004, offsets 2/1/5). |
| `LicenseOnlineInfo() ([]TcLicenseOnlineInfo, error)` | The online license table: record count then 48-byte records (group 0x01010006). |
| `LicenseName(id [16]byte) (string, error)` / `LicenseOrderNo(id [16]byte) (string, error)` | Per-license name/order number (groups 0x0101000C/0x0D, read+write of the license ID). |
| `ListECatMasters() ([]ECatMasterInfo, error)` | EtherCAT masters: device id, type, name, absolute NetId (group 0x5000 family). |
| `ReadECatSlaves() ([]ECatSlaveState, error)` | Slave station addresses and state-machine states (groups 0x6/0x7/0x9). |
| `ReadDcStat() (DcStat, error)` | Distributed-clocks statistics table (group 0x2F, offset 0, 96 bytes). |
| `DcStatCommand(offset uint32) error` | dc-diag control: `DcStatOffClear`/`Activate`/`Deactivate` (zero-data write). |
| `PciScan(pciID uint64) ([]PciScanDevice, error)` | Router PCI bus scan for a vendor/device/subsystem quadlet (group 5, offset 0x3, read+write). |

All methods enforce the exact wire sizes the C++ client expects and
report `ads.ErrInvalidData` on short answers.

## Windows registry (.REG)

Mirror of the C++ `RegistryAccess`: enumerate, import, and export
Windows registry trees over the `IGrpReg*` index groups (200–208),
plus a device-free `.REG` file codec.

| Method | Description |
|---|---|
| `EnumerateRegistry(key RegistryEntry, regFlag uint32, bufferSize uint32) ([]RegistryEntry, error)` | Page through values (`RegFlagEnumValueVTD`) or subkeys (`RegFlagEnumKeys`) of `key`; stops at the device's not-found terminator. |
| `ExportRegistry(keyPath string) ([]byte, error)` | Render a key subtree as a `.REG` file (header, keys, values). |
| `ImportRegistry(data []byte) error` | Apply a `.REG` file: value writes and `[-Key]` deletions. |
| `VerifyRegFile(data []byte) ([]byte, error)` | Parse then re-render a `.REG` file without touching a device; byte-identical round trip on well-formed input. |
| `ParseRegFile(data []byte) ([]RegistryEntry, error)` | Parse a `.REG` file into `RegistryEntry` records. |

`RegistryEntry` carries `Hive`, `Buffer` (NUL-terminated path, or for
values: name NUL + type LE32 + data), `KeyLen`, `Type`, and `DataLen`;
`IsKey`/`IsForDeletion` classify entries and `Write` renders one.
Type constants: `RegNone`, `RegSZ`, `RegExpandSz`, `RegBinary`,
`RegDWORD`, `RegMultiSz`, `RegQWORD`.

The codec mirrors the C++ `RegistryAccess` quirks verbatim so output
is byte-identical: `dword:` values are stored little-endian but
re-exported big-endian (`0000002a` → `2a000000`), hex lines wrap at
76 columns with `\` + two-space continuations, and `ExportRegistry`
reverses sibling key order like the C++ queue-front insert. Two
stricter-than-C++ deviations: invalid hex digits and over-long
`dword:` literals are rejected instead of silently truncated.

## Errors and concurrency

- Device and router errors arrive as `*ads.Error` (header ErrorCode first,
  then payload Result); wire errors carry Beckhoff error codes.
- Sentinels: `ads.ErrNotConnected` (before `Connect`), `ads.ErrClosed`
  (after `Close`), `ads.ErrSyncTimeout` (per-request deadline exceeded).
- All public methods are safe for concurrent use but serialize: one
  outstanding request per client, like the C++ `AdsSyncApi`. For parallel
  throughput use one client per target/connection.
- Stale responses (late answers of timed-out requests) are discarded, never
  fatal — the waiter keeps waiting until its deadline.

## Protocol logging

`Logging(level slog.Level)` sets this client's protocol log level;
**Error by default** (the client emits nothing at Error, so it is
silent) — only levels below Info print, so
`Logging(slog.LevelDebug)` turns frame logging on. When on, the target
bind, the router handshake, every request/response frame, and `Close`
print to stderr, each line prefixed with the calling function:

```text
[Connect] target=127.0.0.1.1.1 port=26000
[portConnect] router=169.168.0.1.1.1 port=30000
[requestSplit] -> cmd=0x0007 len=12 invokeId=1
[requestSplit] <- invokeId=1 flags=0x4 err=0x0 len=8
```

Debugging aid only — console (stderr) output, no file logging. Call sites
are guarded by `Enabled()`, so the hot path stays allocation-free while
off. Each client holds its own logger; the client, server, and router
toggles are independent.

## Help

- **Common problems** — see *Errors and concurrency* above; enable
  protocol logging (`Logging(slog.LevelDebug)`) to watch every frame.
- **Wire-level questions** — the [integration harness](../integration/README.md)
  drives this client against Beckhoff's C++ AdsLib server double and `adstool`.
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