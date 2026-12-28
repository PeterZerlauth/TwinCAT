# Changelog

## [Unreleased — 2026-12-28]

### Added
- **Alignment-aware reflection codec**: `ads.ReflectType`/`ReflectEncode`/
  `ReflectDecode` take an explicit `ads.StructLayout` (layout-first, like
  `EncodeStructValue`). `LayoutAligned` (the TC3 default) pads each struct
  field to its natural alignment — strings/char arrays align to 1, nested
  structs to their largest member's alignment capped at 8 — and rounds the
  image up; `LayoutPacked` keeps the old tight behavior. Server
  `AddReflectSymbol`/`AddReadOnlyReflectSymbol` capture the table's pack
  mode at Add time (later `SetPackMode` does not relayout existing
  symbols, mirroring struct symbols); client `ReadReflect`/`WriteReflect`
  follow the client's `SetPackMode`. Breaking: the three `ads.Reflect*`
  functions gained a leading `layout` parameter.
- **Nested STRUCT fields in the positional struct API**: `ads.StructField`
  now accepts BIGTYPE members — either a nested `[]StructField`
  (`ads.NestedStructField`) or a raw `[]byte` sub-image
  (`ads.RawStructField`) — and `StructImageSize`/`EncodeStructValue`/
  `DecodeStructValue` lay them out per the Beckhoff Alignment rule: a
  nested struct instance sits at a multiple of its largest member's
  alignment (capped at 8), not `min(size, 8)`, so a 12-byte
  `{DINT,DINT,DINT}` aligns to 4. Decode returns a nested field as
  `[]StructField` (names + values) and a raw field as a `[]byte` copy.
  Server `AddStructSymbol` and client `ReadStruct`/`WriteStruct` pick
  this up with no API change.
- **PLC-driven struct discovery (`ReadStructAuto`/`WriteStructAuto`)**:
  the client decodes and encodes struct symbols straight from the
  server's 0xF00E data type registry — no positional field spec. A
  struct symbol's upload carries its PLC type name; the client looks
  that type up in the registry and decodes each member at the wire
  `Offset` the registry declares (C# `Member.cs` semantics), so TC3
  alignment, padding and FB prolog/epilog follow the PLC's own layout
  instead of being recomputed. `client.StructMember` (`{Name, Value}`)
  carries the decode; nested structs are `[]StructMember`, arrays
  `[]any`, enums the raw integer, strings `string`. `WriteStructAuto`
  matches members to registry entries by name and writes the whole
  image, leaving unmentioned members zeroed — real-PLC evidence
  (`FB_RealtcRpc`: 16 bytes, member at offset 8) shows this also
  zeroes a function block's implicit prologue, so writing FB
  members can clobber the instance; the semantics stay and the
  hazard is documented. Server side gains
  `AddStructSymbolWithTypeName` / `SymbolTable.AddStructSymbolWithTypeName`
  so a struct symbol's upload carries the registry key. Depth-bounded
  recursion; image-bounds and registry-miss errors are loud.
- **PLC symbol attributes (server + client)**: symbol upload entries
  now carry the PLC attribute section (real-PLC evidence:
  `const_runtime_replaced` on `LREAL_CONST.*`, `TcContextName: PlcTask`
  on `__PlcTask` — see `cmd/plcclient/work.md`). `ads.SymbolEntry`
  grows `Attributes []DataTypeAttribute` (same wire shape as the data
  type attribute section: u16 count, then per attribute two u8 lengths
  and NUL-terminated name/value — `AdsAttributeEntry`), the parser
  walks the flag-gated trailing sections in C# order (type GUID,
  attributes, extended flags) instead of jumping to `EntryLength`, and
  the encoder writes the section and sets the new `SymFlagAttributes`
  (0x1000) / `SymFlagExtendedFlags` (0x8000) bits automatically.
  Server symbols carry attributes (`Symbol.Attributes`, deep-copied on
  `Get`/`Download`) with `SymbolTable.SetAttributes(name, attrs)` to
  set or clear them (u8-length cap 255 enforced); download blobs carry
  them through. `client.ListSymbols`/`ReadSymbol` surface them, and the
  name cache keeps them. `cmd/plcclient` prints an Attributes column.
- **PLC data type upload (server + client)**: the server grows a named
  data type registry — `server.AddDataType` / `SymbolTable.AddDataType`
  register `ads.DataTypeEntry` values (structs with sub-entries, arrays
  with dimensions, enums with value images, attributes). New wire groups:
  `0xF00E` SYM_DT_UPLOAD serves the packed type blob (chunked, resuming
  by entry index via the offset's high bit — the C# `TypeEntryMarshaler`
  packing rule including the 42-byte minimum-lookahead), and `0xF00F`
  UPLOADINFO2 returns the v3 upload info (symbol + data type counts,
  blob sizes, UTF-8 code page; a short read is the invalid-size error,
  matching `AdsSymbolicServer`). `ads` gains the codec —
  `ParseDataTypeEntries`/`EncodeDataTypeEntries`, `ParseUploadInfo`
  (v1/v2/v3) — tolerant of opaque trailing sections (refactor/deref/
  extended-flags) real PLCs emit. Client `ListDataTypes()` mirrors
  `ListSymbols`: reads the upload info (0xF00F, falling back to legacy
  0xF00C), then the blob in 64 KiB chunks, verifying the count.
- **`client.ReadWriteInto` / `client.ReadWriteByHandleInto`**: the
  CmdReadWrite read-back decodes straight into a caller buffer (read size
  = `len(buf)`), completing the zero-alloc Into family (`ReadByNameInto`,
  `ReadByHandleInto`, `ReadWriteInto`). Short read-backs return the byte
  count; overlong responses are `ErrInvalidSize`; not-found invalidates the
  cached handle like the allocating pair. The benchmark `rw_hnd` sweep op
  switches to it for AdsLib caller-buffer parity.
- **Go type-system symbols (server + client)**: the wire layout can now
  come from a Go type. `ads` gains a reflection codec — `ReflectType`,
  `ReflectBase`, `ReflectEncode`, `ReflectDecode`, `ScalarDT` — packing
  scalars, nested structs, and fixed arrays into the packed LE BIGTYPE
  image (`[N]byte`/`[N]uint16` ride as STRING/WSTRING buffers). Server
  `AddReflectSymbol`/`AddReadOnlyReflectSymbol` register such symbols; a
  **pointer source binds the value live** — reads re-encode from the Go
  value and writes decode into it under the table lock (the owner
  synchronizes their own concurrent access); plain values are an
  encode-once snapshot. Symbol download rejects redeclaring live-bound
  symbols. Client `ReadReflect(name, ptr)`/`WriteReflect(name, value)`
  move whole Go types across the wire with strict type+size drift checks.
- **Server value ergonomics**: `Add`/`AddSymbol`/`AddWithTypeName`/
  `AddSymbolWithTypeName`/`AddReadOnlySymbol` accept `any` — `[]byte`
  stays the raw image (fully backward compatible), anything else encodes
  via the data type. New `AddStringSymbol`/`AddWStringSymbol` (PLC
  STRING/WSTRING buffers) and `AddEnumSymbol` (explicit PLC type name),
  each with read-only variants at table and server level.
- **Router zero-config defaults**: `NewRouter` accepts a missing config
  file — the router starts with defaults instead of failing: `Name` =
  local hostname, `NetId` = first non-loopback IPv4 + `.1.1` (derived at
  `Start`; clear error when the host has none), `TcpPort` 48898,
  `TlsPort` 8016, Secure ADS off. Sparse configs take the same defaults
  for absent fields. `validate()` no longer requires `AmsRouter.NetId`.
- **Benchmark baseline 2026-12-28e promoted** (`results/latest.csv` +
  dated copy): the first three-column run (Go + C++ AdsLib + C# full
  stack, 387 rows). Parity geomean 1.41 over the 136 go/cxx cells; the
  C# full-stack column measures 3.2–20.2× behind per command, and its
  sweep stops at the known concurrent 1 MiB write drop. Charts
  regenerated (`parity.svg`, nine-run `development.svg`).

### Changed
- **Breaking: data type constants renamed to PLC-native names**: `ads`'
  symbol data type codes drop the `DT` prefix and carry the IEC type
  name — `DTInt`→`INT`, `DTDInt`→`DINT`, `DTReal`→`REAL`, `DTLReal`→
  `LREAL`, `DTSInt`→`SINT`, `DTByte`→`BYTE`, `DTWord`→`WORD`,
  `DTDWord`→`DWORD`, `DTLInt`→`LINT`, `DTLWord`→`LWORD`,
  `DTString`→`STRING`, `DTWString`→`WSTRING`, `DTBool`→`BOOL`,
  `DTBigType`→`BIGTYPE`, `DTVoid`→`VOID`. The wire codes are
  unchanged; only the Go identifiers move (e.g. `ads.DINT` is still
  0x03). The `DTFlag*` data type flags keep their names. Pre-1.0
  breaking, sanctioned while VERSION is 0.5.0-pre.
- **Breaking: RPC index groups moved 0xF00D/0xF00E → 0xF011/0xF012**:
  real TwinCAT firmware claims 0xF00D (SYM_DOWNLOAD2), 0xF00E
  (SYM_DT_UPLOAD) and 0xF00F (UPLOADINFO2) for its symbol/type system,
  so this stack's custom RPC call/method-info groups had to move off
  them (`IGrpRpcCall` = 0xF011, `IGrpRpcMethodInfo` = 0xF012 — free per
  AdsDef.h). Pure group-number change: the wire payloads are untouched,
  and all Go code references the groups by named constant. Pre-1.0
  breaking, sanctioned while VERSION is 0.5.0-pre; a Go client and a Go
  server from this repo stay in sync automatically.
- **Breaking struct layout rework — TC3 pack mode + `SetPackMode`**: TC3
  DUTs lay members out with the 8-byte system alignment by default (the
  Beckhoff "Alignment" rules; `{attribute 'pack_mode' := '0'/'1'}` packs);
  the positional struct API was packed-only, so `WriteStruct` failed
  against real PLCs (`MAIN.stTest` {DINT, BOOL, REAL} is 12 bytes aligned,
  9 packed). `ads` gains `StructLayout` (`LayoutAligned` is the zero
  value = the TC3 default; `LayoutPacked`), `StructImageSize`, and
  layout-aware `EncodeStructValue`/`DecodeStructValue` — decode tolerates
  padding gaps and trailing pad, pinned to the Beckhoff doc samples.
  Client `ReadStruct`/`WriteStruct` and server `AddStructSymbol*` no
  longer guess the layout: `client.SetPackMode` and
  `server/SymbolTable.SetPackMode` pick it, defaulting to aligned; a size
  mismatch fails loudly with both computed sizes and the `SetPackMode`
  hint. The reflection codec still packs (Go layout rules).
- **Benchmark baseline 2026-12-28g promoted + chart rework**: `rw_hnd` now
  sweeps through `ReadWriteByHandleInto` (see the Added entry above),
  completing caller-buffer parity across the sweep. Overall parity geomean
  1.41 over the 136 go/cxx cells; the large-payload group stays at 0.96× —
  the remaining gap is the shared client/router/server payload-copy ceiling,
  documented not chased (the in-process A/B confirms the one-copy saving the
  sweep cannot resolve within its ±15% swing). The C# baseline is a separate
  `-cs-only` re-run; one `write_hnd` 1 MiB cell carries 16 transient errors
  from the known registration drop and is excluded from the ratio table.
  Charts reworked: `parity.svg` aggregates the sweep's 14 commands into
  Beckhoff's 8 basic ADS commands (Read Device Info, Read, Write, Read
  State, Write Control, Add/Delete Notification, Device Notification, Read
  Write); each bar is the geomean of the row's go/cxx cells, the per-command
  ratios are listed underneath, and `Write Control` (cxx-only) shows as a
  placeholder — `syminfo`/`list`/`dtypes`/`download` ride inside the Read/
  Write rows. `development.svg` uses linear axes starting at 0 with
  5000-step gridlines; every value axis starts at 0.0. Dated copy
  `results/2026-12-28g.csv`, nine-run trend.
- **Benchmark read-path parity + baseline 2026-12-28f promoted**: the sweep's
  `read_name`/`read_hnd` ops now use the zero-alloc `ReadByNameInto`/
  `ReadByHandleInto` variants with per-worker reused buffers — mirroring
  AdsLib's reused caller-buffer decode — and the server extracts the 0xF004
  name tail only when a read hook is set. Large-payload parity rises 0.92× →
  0.97× (worst cell 0.66× → 0.78×); overall geomean 1.41 → 1.42 over the 136
  go/cxx cells, small-payload and fixed-command groups unchanged. Dated copy +
  charts regenerated (ten-run `development.svg`).
- **Breaking server RPC rename**: `server.RegisterRpc2` → `server.RegisterRpc`
  (and `server/rpc2.go`/`rpc2_test.go` → `rpc_reflect.go`/`rpc_reflect_test.go`,
  error prefix `rpc2:` → `rpc:`) — the "2" suffix was a historical artifact;
  the client side is already `client.InvokeRpc`. Pure rename: no behavior or
  wire change; all call sites, tests, and the READMEs updated in the same
  commit.
- **Breaking client raw-I/O rename**: `client.ReadRaw` → `client.Read`,
  `client.WriteRaw` → `client.Write`, and the companion `client.ReadRawInto`
  → `client.ReadInto` — C# parity (Beckhoff's raw pair is `Read(ig, io,
  buffer)` / `Write(ig, io, data)`); step 4 of the rename plan in
  `client/roadmap.md`, unblocked by the `ReadAny`/`WriteAny` rename above.
  Pure rename: no behavior or wire change; all call sites, tests, and the
  READMEs updated in the same commit.
- **Breaking client rename**: `client.SymbolInfo` → `client.ReadSymbol` —
  C# parity (`ReadSymbol(name)` returns the symbol's type/size/flags info).
  Pure rename: no behavior or wire change; internal consumers, all test
  suites, and the docs updated (step 2 of the rename plan in
  `client/roadmap.md`).
- **Breaking client typed-I/O rename**: `client.Read` → `client.ReadAny`
  and `client.Write` → `client.WriteAny` — C# parity (Beckhoff's `ReadAny`
  is the dynamic-type read), and it frees the bare `Read`/`Write` names for
  the raw wire pair in the planned follow-up (`ReadRaw` → `Read`,
  `WriteRaw` → `Write`; see the rename plan in `client/roadmap.md`). Pure
  rename: no behavior or wire change; all call sites, tests, and the READMEs
  updated in the same commit.
- **Read-path deduplication**: `ReadRaw` and `ReadByName` shared the same
  request → parse → result-check → cache-invalidation → size-clamp block;
  it now lives in one `sendRead` helper (each caller passes its own
  not-found invalidation closure). Pure refactor: identical error labels,
  invalidation guards, and wire bytes (full gate + 55/0/0 cxx harness).
- **Notification API renames + typed transmission mode**:
  `Client.Notifications` → `Client.AddNotification`,
  `Client.DelNotification` → `Client.DeleteNotification` (API review;
  names now mirror AdsLib's Add/DelNotification pair). The transmission
  mode parameter is now the `ads.TransMode` enum instead of a bare
  `uint32` (`ads.TransServerCycle`, `ads.TransServerOnCha`, …); the wire
  struct field stays `uint32` with an explicit conversion at the
  boundary, so no wire bytes change.
- **Frame-buffer reuse on the write/forward hot path**: new
  `ads.EncodeFrameSplitInto` writes one frame into a caller-owned buffer
  — byte-identical to `EncodeFrameSplit`, but it reuses the capacity when
  that is large enough and grows geometrically when it is not. The client
  `roundTrip` keeps a per-client `writeBuf` (race-free: `reqMu` allows one
  outstanding request and `conn.Write` is synchronous) and the router's
  `writeFrame` a per-`amsConn` buffer under `writeMu`, so neither allocates
  a frame per request/forward. 64 KiB write round trip: 145.9 → 98.3 µs/op
  (−33%) and 360,776 → 213,275 B/op (−41%), 19 → 16 allocs; 64 KiB read:
  129.7 → 95.3 µs/op as the response forward stops allocating. Wire bytes
  unchanged (golden tests + the 55/0/0 C++ AdsLib harness). The read path's
  *returned* payload still allocates unless the caller uses the `…Into` API
  below — that is the API contract, not overhead.
- **`CmdReadWrite` split-send**: `ReadWrite`/`ReadWriteByHandle` now send
  the 16-byte request header and the write data as two parts in one frame
  copy (`requestSplit` + new `ads.ReadWriteRequest.EncodeHeader`), instead
  of copying the write data into an intermediate payload buffer that
  `requestSplit` then copied into the frame again. Wire bytes unchanged;
  a 64 KiB round trip drops from 20 to 19 allocs and ~803 KB to ~729 KB
  per op. `WriteRaw`/`WriteByHandle` already used the split path.
- **Empty `allocator` package removed**: the server's `allocator.Allocator`
  seam — an empty struct whose only method was `make([]byte, n)`, introduced by
  the allocator rework below — is deleted; handlers call `make` directly. No
  buffer pooling was ever added on top of it, so this is pure simplification:
  no wire, behavior, or measurable performance change. Supersedes the
  `allocator`-package clause of the "Server allocator rework" entry below.
- **Breaking client handle-API rename**: `client.CreateVariableHandle` →
  `client.CreateHandle` and `client.DeleteVariableHandle` →
  `client.DeleteHandle` — shorter, and consistent with the
  handle-based I/O names (`ReadByHandle`/`WriteByHandle`). Pure rename:
  no behavior or wire change; internal callers, all test suites, and the
  client README/roadmap updated; the C++ harness keeps the AdsLib names.
- **Struct-based RPC API replaces `InvokeRpcMethod`**: the client exposes
  `InvokeRpc(symbolPath, methodName string, in, out any) error`
  (`client/rpc_struct.go`). `in`/`out` are struct pointers whose fields map
  positionally onto the 0xF00E declaration — the first `out` field receives
  the return value, the rest are the OUT parameters; `nil` (or a nil pointer)
  marks an absent side. IN fields accept Go scalars (named types convert),
  `string` or exact-size char arrays for STRING/WSTRING, `[]byte` for BIGTYPE;
  OUT fields decode into matching types. All shape validation (field counts,
  types, encodability) runs before any wire traffic. The old
  `InvokeRpcMethod(...any) (any, []any, error)` is removed, not deprecated.
- **Client connection lifecycle extracted** to `client/connection.go`
  (`Dial`, `DialTimeout`, `connectRouter`, `portConnect`, `readLoop`); the
  duplicated dial+TCP_NODELAY+handshake sequence folded into `dialGateway` +
  `attachConn`. `LocalAddr()` is now private `localAddr()` — no external
  consumer needed it (assertions moved in-package). No wire/behavior change.
- **Server allocator rework**: removed the `server/internal_zalloc` arena and its
  package-level `sync.Pool` singleton; response payloads now use the standard Go
  allocator via a per-instance `allocator.NewAllocator()` (new `allocator` package).
  No shared allocator state, no wire/behavior change. Benchmarks: server request
  path ~4% faster, handler micro-benchmarks 12–31% faster. Supersedes the
  2026-12-24 arena-allocator entries below.
- **`ads/errors_tables.go`**: `codeName` switch (136 cases) → `map[uint32]string`
  lookup (behavior-preserving, O(1)); file back under the ~400-line threshold.
- **`client/rpc.go`**: removed unused `rpcReader.checkCount`/`param` helpers
  (the only staticcheck U1000 warnings).
- **`client` mutex reduction**: `cacheMu` and `notifyMu` merged into `stateMu`
  (4 mutexes → 2: `reqMu` gates the one-outstanding-request model, `stateMu`
  guards all shared state); `nextInvokeId` no longer locks (its only caller
  holds `reqMu`). No behavior or wire change.
- **TCP_NODELAY on AMS connections** (client, router, server): the AdsLib
  reference sets it; disables Nagle latency on small AMS frames. No measurable
  harness effect (within run-to-run noise), but correct for real routed links.
- **Single-copy write-path frames**: new `ads.EncodeFrameSplit` +
  `WriteRequest.EncodeHeader` let `WriteRaw` build the request frame in one
  allocation, copying the payload once instead of twice. Wire-identical (golden
  tests + C++ AdsLib integration). A/B run: large writes (>=64 KiB) ~13% faster.
- **Client API cleanup**: `GetState` renamed to `ReadState`; the client
  `SetState` is removed (the write-control counterpart stays unexposed by
  design); the redundant `closed` field is gone — closure is signalled via
  `closedCh` alone. No wire change.
- **Repo adopts golangci-lint** (v2.16.0): `.golangci.yml` enables 48
  linters on top of the standard five; gosec/err113/noctx/wrapcheck stay off
  by design (reasons in the config header); test files and `benchmark/` carry
  exclusion rules. CI runs it on Linux. ~65 files fixed (errcheck, unconvert,
  forcetypeassert, prealloc, nestif, lll, …); no wire/behavior change.
- **RPC registration**: the manual `RpcMethod`/`RpcParam`/`RegisterRpcMethod` are now
  unexported implementation details; `RegisterRpc` is the only public registration
  API. The examples (`cmd/adsserver`) and tests were migrated to it. The wire format
  and the client's `InvokeRpcMethod` are unchanged.
- **README.md restructured on the DomPizzie template**: description → getting
  started (dependencies / installation / running the demo) → usage (Go libraries
  + plcclient) → testing → help → documentation map → authors → version history
  → license → acknowledgments; plain-prose tone, status folded into the feature
  and version-history sections (Secure ADS S1–S4 + e2e done, no longer "HELD").
- **Code comments clarified** across `ads/` (error catalog), `server/` (handler,
  lifecycle, startprocess, struct), and `cmd/` (the three mains).
- **Client unit tests split**: black-box tests moved to `client/test/`
  (`package client_test`, TCP fake-router scaffolding in `helpers_test.go`);
  white-box tests stay in-package. No API/wire change.
- **Docs refresh**: new `integration/README.md` (C++ harness layout, one-time
  builds, `cxx`/`realtc` run instructions, live-PLC env-var reference) and
  `cmd/plcclient/README.md` (flags, commands, troubleshooting for the manual
  live-PLC CLI); root README documentation map extended and the benchmark
  cell-count wording corrected; `router/README.md` now links the root
  `config.json.example` with a working relative path. Every first-party
  README now follows the same DomPizzie template as the root: description
  → getting started (dependencies / installing / executing program) →
  reference content → help → authors → version history → license →
  acknowledgments, so the doc family reads as one set.

### Removed
- **Intermediate benchmark snapshots**: `results/2026-12-28b.csv` and
  `results/2026-12-28f.csv` dropped — mid-cycle baselines superseded by
  28e/28g; their findings live in the entries above and in `roadmap.md`.
  `development.svg` regenerates as a nine-run trend.

### Added
- **Read-into-buffer API**: `ReadRawInto`, `ReadByHandleInto`, and
  `ReadByNameInto` decode the `CmdRead` response payload straight into a
  caller-owned buffer, removing the per-response payload allocation on
  the client read path — the last real C++ AdsLib advantage (its reused
  `readBuf` scratch). The frame core is refactored around `roundTrip`:
  the readLoop reads the frame header first and lands a matching
  response payload directly in the armed decode target, holding the
  target lock across the write so a timed-out request's buffer is never
  written afterwards; oversized/malformed responses fall back to
  fresh-buffer parsing. A full 1 MiB read round trip runs ~7% faster and
  allocates ~20% fewer bytes per op (5.28 → 4.23 MB); wire format
  unchanged, existing read methods untouched.
- **Typed generics `client.ReadValue[T]` / `client.WriteValue[T]`**:
  name-based value I/O with compile-time types — `v, err :=
  client.ReadValue[int32](c, "MAIN.n")`. Verifies the symbol's ADS type and
  wire size match `T` exactly before any traffic; supports the 11 scalar Go
  types (bool, int/uint 8–64, float32/64). Additive — `Read`/`Write`/
  `ReadByName`/`WriteByName` unchanged.
- **`ReadValue`/`WriteValue` string support**: `string` maps to
  STRING/WSTRING (fixed NUL-terminated PLC buffers, written at the symbol's
  wire size) with strict type verification; structs stay on
  `ReadStruct`/`WriteStruct`.
- **`-maxconc` benchmark flag**: caps the Go concurrency sweep (e.g. `-maxconc
  16` drops the 64-worker level) to cut benchmark CPU load. The C++ sweep's
  concurrency is fixed in the prebuilt binary.
- **Benchmark snapshot** `benchmark/results/2026-12-27.csv` (post-optimization
  full run; supersedes the earlier same-day pre-optimization snapshot).
- **LICENSE (GPL-3.0)** at repo root + README license section. The vendored
  `third_party/ADS/` C++ reference stays under its own MIT license (Beckhoff);
  MIT→GPL-3.0 inclusion is one-way compatible and the tree keeps its notice.
- **Generic RPC registration `server.RegisterRpc`**: the public, type-safe way to
  host an RPC method — `RegisterRpc(s, "MAIN.calc", "Sum", func(a, b int32) int32 {…})`.
  It reflects over the handler's signature: any number of inputs, automatic Go→ADS type
  mapping (bool, int8/16/32/64, uint8/16/32/64, float32/64, and a void return), and
  descriptive registration-time errors for unsupported types. Variable-size types
  (STRING/WSTRING/BIGTYPE) and OUT parameters stay internal — they are not part of the
  public API.
- **Symbolic name-based server hooks** `OnReadBySymbol`/`OnWriteBySymbol`/
  `OnReadWriteBySymbol`: serve value-by-name (`IGrpSymValByName`) access through the
  symbol table, alongside the raw index-group/offset hooks.
- **Arena allocator for the server hot path** (`server/internal_zalloc`): the
  `Serve` loop owns a per-connection bump arena (response payloads are arena-owned
  and written synchronously — zero copies, `Reset` per frame, `Deinit` on exit);
  direct `HandleFrame` callers (router in-process dispatch, tests) check an arena
  out of a `sync.Pool` and get the payload copied into owned memory before the
  arena is reused. Removes the unbounded memory growth (no `Reset` was ever
  called before) and the shared-arena concurrency hazard.
- **Secure ADS end-to-end integration tests** (`integration/router/tls_test.go`):
  client → RouterA →(TLS route, fingerprint-pinned)→ RouterB → server round-trip;
  wrong-fingerprint refusal; credential auth (accept + error-4 refusal). Closes
  the "Secure ADS — full integration test" gap from roadmap.md.
- **Handler benchmarks** (`server/benchmark_test.go`, `client/benchmark_test.go`):
  allocation rates for the Read/Write/ReadWrite/ReadDeviceInfo/ReadState handler
  paths and the client `DeleteVariableHandle` path.
- **macOS support**: `nproc` fallback in the C++ harness build scripts,
  `macos-latest` in the CI Go-test matrix, darwin (amd64/arm64) targets in
  the release build/package loops.
- **`server/README.md` and `router/README.md`**: public API references
  matching `client/README.md`; root README links and documentation map
  updated.
- **Opt-in protocol logging** (`logging/` package): new root `logging/`
  package with a toggleable `*Logger` (stderr, `[function]` line prefix,
  `Enabled()` guard for allocation-free hot paths); client, server, and
  router each hold their own instance and expose `Logging(on bool)`
  (**off by default**, independent per package). Wired call sites: client
  `Connect`/`portConnect`/`requestSplit`/`Close`, server `dispatch` (all
  inbound frames, covering `Serve` and `HandleFrame`), router `dispatch`
  (all inbound frames, local + remote). Debugging aid only; no behavior
  change while off (full gate set + cxx harness 55/0/0 re-verified).

### Fixed
- **Data race in the server arena allocator** (found by `go test -race`): the
  package-level/shared `zalloc.Arena` was used concurrently by all connections
  (bump-pointer race, panic under load). `Serve` now owns a per-connection arena;
  `HandleFrame` uses a pooled arena with payload copy-out. Wire format unchanged —
  verified byte-identical against the C++ AdsLib + AdsTool harness (9/9 with
  `-tags cxx`).
- **Router TLS route framing** (`router/route.go` `readLoop`): TLS route conns were
  decoded with the plain 6-byte-header framing; they now use headerless
  `DecodeFrameSecure`, matching what the TLS peer sends.
- **`readErrorPayload` stale `ReadLength`**: reused arena memory could leave garbage
  in the unread `ReadLength` field (clients reject read errors with ReadLength ≠ 0);
  the field is now explicitly zeroed.
- **Router/client shared arenas removed**: the TLS-handshake and `DeleteVariableHandle`
  allocations (rare, per-connection paths) use plain `make` again, removing the same
  race class from `router/` and `client/`.
- **Router localhost NetId alias**: the router now treats `ads.NetIdLocalhost`
  (127.0.0.1.1.1) as a local target alias for local (non-route) connections — a
  local client can address same-host servers with it whatever the router's
  configured NetId is (previously that only worked when the router's NetId *was*
  the localhost alias; otherwise local clients got `ErrMissingRoute`). This
  reproduces the observable Beckhoff behaviour (e.g. `tcadstool 127.0.0.1.1.1
  state` on a real device). The alias never applies to frames arriving from
  remote routers, and pushes from local servers to the alias are delivered.

- **Dead flags in `cmd/adsserver`**: `-filedir` and `-enableproc` were parsed
  but discarded; they now wire to `SetFileRoot` / `SetProcessSpawning`. The
  example's by-symbol hooks — redundant with the built-in table defaults —
  are removed with them.

### Removed
- **`client.SymbolInfoRaw`**: the raw-blob single-symbol info read is gone;
  `SymbolInfo` covers it — same 0xF009 name-tail request on every call, plus
  a cached handle lookup and a parsed/cached entry. The benchmark sweep's
  `syminfo` cell now calls `SymbolInfo`; per-op wire traffic is unchanged
  (one 0xF009 read), so parity numbers carry over.
- **`client.ReadInto`**: the raw group/offset read-into variant is removed
  from the public API — it landed this cycle as `ReadRawInto`, was renamed
  `ReadInto` in the step-4 rename, and is now dropped as unnecessary.
  Into-reads use `ReadByHandleInto` / `ReadByNameInto`; the raw index-group
  path stays covered by `Read`. `ReadByHandleInto` absorbs the decode-target
  logic it previously delegated; no wire or behavior change.

## [0.5.0-pre-release-2026-12-23] — Pre-Release

### Added
- **Phase 4 benchmark harness**: Go vs AdsLib C++ comparison across full command set
  - 280-row results table (`benchmark/results/latest.csv`), zero errors on every row
  - Go sustains ~90–104% of AdsLib C++ throughput across all commands and payload sizes
  - Only gap: 64 KiB–1 MiB writes at concurrency 64 (56–71%, payload-copy cost)
  - Push rate matches within a few percent (~950 pushes/s at conc=1 = 1 ms server floor)
- **10 in-process `testing.B` microbenchmarks** behind `//go:build` tag:
  - FrameEncode/Decode, SymbolGetByName/ByHandle, SymbolInfoByName,
  - SymbolUploadBlob, HandlerReadByHandle/ReadWrite/ReadState, RouterDispatchRead
- **Dated snapshots** alongside `latest.csv` in `benchmark/results/` (e.g. `2026-12-23.csv`)
- **Wire-parity documentation**: custom `AmsRequest` frames byte-for-byte (C++ client),
  name-tail READs 0xF004/0xF009, one `AmsRouter` per worker
- **Client.SymbolInfoRaw** (raw 0xF009) so symbol info hits the wire on every op
- **`Connect` redesign** (`Dial` + `Connect` separation) used by all three dial sites
- **Full ADS server**: READ/WRITE/READ_WRITE/READ_STATE/WRITE_CONTROL/READ_DEVICE_INFO
- **Symbol index groups** 0xF003–0xF00C, 0xF100
- **Device notifications**: ADD 0x06 / DEL 0x07 / push 0x08 (SERVERCYCLE/ONCHA)
- **RPC support**: IGrpRpcCall 0xF00D / IGrpRpcMethodInfo 0xF00E

### Changed
- **Task.md**: Phase 4 checked off (`[x]`); Phase 3 stale checkbox also ticked
- **roadmap.md**: Phase 4 section marked COMPLETE; status line updated to "Phase 3 (RPC + rich types) done; Phase 4 (benchmarks) done. Remaining: Secure ADS (TLS) — held by user"
- ** benchmark/README.md**: expanded wire-parity section, full-run results summary, dated-snapshot note
- **benchmark/doc.go**: enhanced package doc with design rationale
- **integration/server/doc.go**: detailed E2E test architecture
- **integration/router/doc.go**: test purpose + build instructions
- **Root README.md**: created — comprehensive pre-release overview

### Fixed
- **staticcheck ST1005**: benchmark/main.go error strings capitalized → lowercase ("parse C++ results row %d: %v")
- **Task.md**: Phase 3 checkbox from `[ ]` → `[x]` (was stale despite complete result text)
- **roadmap.md status line**: updated from "Phase 3" to "Phase 4" completion

### Known
- **Secure ADS (TLS)**: held by user (S1 on hold since 2026-12-22; `SECURE_ADS_SPEC.md`)
  — no code written yet; RPC + rich types took precedence
- Benchmark harness is **opt-in** (`//go:build benchmark`); never part of default `go test ./...`
- C++ client requires prebuilt `integration/server/build/AdsLib/libAdsLib.a`

---
*Pre-release generated 2026-12-23. See git tag `v0.5.0-pre-release-2026-12-23` for the exact commit.*