# Roadmap — Beckhoff ADS C++ → Go (master)

Module: `github.com/PeterZerlauth/TwinCAT` · Source reference: `third_party/ADS/`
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
| `server/` | [server/roadmap.md](server/roadmap.md) | ADS server: symbol table, command handler, device info, registration, notifications (S1–S9 + Phase 3) |

## Ground rules
- **No external dependencies** — standard library only (`net`, `encoding/binary`, `sync`, …).
- **Client is synchronous** — blocking request/response, one outstanding request
  per port, no async/callback machinery.
- **Flat & simple** — no nested/closure-heavy functions unless truly needed.
- **Minimal** — only what is required to speak ADS end-to-end.
- **Binaries in `cmd/` are for deployment**; unit tests and coverage targets are
  focused on the library packages (`ads`, `router`, `client`, `server`).


## Explicitly NOT in scope (for the start)
- `ECatAccess`, `MasterDcStatAccess` (EtherCAT) — not needed.
- Logger / `Log.cpp` — no logging framework; plain `error` returns only.
- Secure ADS / TLS (`TlsSocket`, `TlsConfig`) — deferred at the start; S1–S4
  are implemented (2026-12-24); the remaining gap is a full integration test
  (see "Secure ADS — full integration test" below).
- `RegistryAccess`, `RTimeAccess`, `LicenseAccess`, `SysServAccess`, `AdsFile`
  (system-service modules) — not needed.
- `RouterAccess` (PCI scan etc.) — not needed.
- Async client — deferred. Notifications (phase 2) are implemented without a
  dedicated dispatcher thread: buffered per-notification channels with a
  drop-oldest ring policy (`client/notify.go`).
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

**Status (2026-12-24):** Milestones 1–6 done; Phase 2 (notifications) done;
client API redesigned to the target-bound shape (`Connect` + dst-free
operations — see the redesign section in client/roadmap.md); Phase 3 (RPC +
rich types) done; Phase 4 (benchmarks) done. **Secure ADS (TLS)** S1–S4 are
implemented (2026-12-24: self-signed/fingerprint, SharedCA, IgnoreCN,
credentials — see SECURE_ADS_SPEC.md); the remaining gap is a full end-to-end
integration test for the secure router↔router path (see "Secure ADS — full
integration test" below).

## User suggestions (high priority)

Recorded from the user on 2026-12-22:

1. ~~Name the raw group/offset read/write methods `ReadRaw` / `WriteRaw`~~
   — **Done**: the user looked for `client.ReadRaw(indexGroup,
   indexOffset, ...)`; `ReadGroup`/`WriteGroup` were renamed
   `ReadRaw(indexGroup, indexOffset, size)` /
   `WriteRaw(indexGroup, indexOffset, data)` (parameter names follow the
   C++ AdsLib convention), all call sites, tests and docs updated.
2. ~~**CLI client suggestions (high priority).**~~ **Done 2026-12-22**
   (commit 94615b4) — the three suggestions recorded as comments in
   `cmd/adsclient/main.go` are implemented: client `ListSymbols()` /
   `DataTypes()` accessors (DataTypes sorted ascending, derived from the
   symbol index), `SetState(st State, data ...byte)` taking a state
   struct, and PLC string handling — new `ads/plcstring.go` codecs
   (STRING(n) = n+1 bytes Latin-1 + NUL zero-padded; WSTRING(n) =
   2*(n+1) bytes UTF-16LE + NUL), `client.Write` special-cases string
   symbols with the entry size, the server accepts variable-size
   STRING/WSTRING (buffer length is the symbol size); `cmd/adsclient`
   gained a `datatypes` command and string parse/format. Unit + e2e
   (`TestClientStringSymbols`) tests green.
3. ~~**Server handler override hooks.**~~ **Done 2026-12-22** — the user
   wants the server's handler
   functions to be overridable so applications can replace the default
   index-group handling later; their sketch:

       s.mu.RLock()
       var err ads.ErrorCode
       if s.OnRead != nil {
           err = s.OnRead(indexGroup, indexOffset, data)
       } else {
           err = ads.DeviceInvalidOffset
       }
       s.mu.RUnlock()

   Implemented with the user's final signatures —
   `OnRead(indexGroup, indexOffset uint, length int) ([]byte, error)`,
   `OnWrite(indexGroup, indexOffset uint, data []byte) error`,
   `OnReadWrite(indexGroup, indexOffset uint, readSize int, writeData
   []byte) ([]byte, error)` — as a **full override**: a non-nil hook
   fully serves the matching command (no fall-through flag, unlike an
   earlier iteration); nil keeps the built-in index groups. Hook errors
   follow one convention: nil or `ads.NoError` (code 0) means success,
   any other error's ADS code is written back to the client; read data is
   clamped to the requested size. The `ads` error catalog was completed
   to the full Beckhoff "ADS Return Codes" table for this. Known
   limitation: the hooks do not see the bytes following the request
   header, so a hooked server cannot serve the name-based index groups
   (the symbol name travels in that tail); custom and handle-based groups
   work, the latter through the `s.Table()` escape hatch. Details and
   tests: server/roadmap.md S10.

4. **Benchmark tests (2026-12-22).** The user wants benchmark tests that
    put the Go stack against the vendored C++ AdsLib reference: every ADS
    command (device info, state, write control, read, write, read+write,
    the symbol index groups 0xF003–0xF00C, notifications) driven under
    load from small to big, so the port's performance vs. C++ is measured
    rather than assumed. All benchmark tests live in a dedicated
    top-level `benchmark/` folder. Plan and design: Phase 4 below.
5. ~~**BIGTYPE (struct/array) symbol support.**~~ **Done 2026-12-22** —
   `DTBigType` is now accepted as a raw little-endian memory image of any
   length ≥ 0 (`variableSize`), the `ads` codec passes `[]byte` through
   (typed client `Read`/`Write` work; `Write` checks the length against
   the declared symbol size), the CLI formats BIGTYPE as hex bytes, 0xF007
   reports the value length (also fixing STRING/WSTRING), and wire parity
   is verified with the vendored C++ AdsLib harness. The plan below is
   kept for the record. The user asked whether
    `server.AddSymbol` supports structs — it does not: `DTBigType`
    (0x41, "struct / array / user-defined type") is explicitly rejected
    by `SymbolTable.Add` ("BIGTYPE and VOID are rejected (no fixed
    encoding)"). This closes the last part of the "rich data types" gap
    in GO-PORT-ANALYSIS.md §17 (STRING/WSTRING landed 2026-12-22,
    commit 94615b4). Plan: accept `DTBigType` in `Add`/`AddSymbol` with
    `value` as a raw little-endian memory image of any length (blob
    length = symbol size, like STRING); READ/WRITE/READ_WRITE over the
    whole blob; symbol uploads report type 0x41 + size; optional client
    passthrough (typed `Read`/`Write` reject BIGTYPE today, `ReadRaw`/
    `WriteRaw` work). Verify wire parity against the vendored C++
    reference. Note: real TwinCAT exposes structs either as a BIGTYPE
    blob or flattened `name.field` symbols — the latter already works
    via per-field AddSymbol.
6. ~~**Write-by-name (0xF004).**~~ **Done 2026-12-22** — `CMD_WRITE`
    with `IGrpSymValByName` is now served: the write data carries the
    NUL-terminated symbol name followed by the value bytes (the first NUL
    ends the name, so the value may contain any bytes — a server-defined
    convention, since no reference client writes by name). The server
    resolves the name and writes through the table with the handle path's
    rules: exact size, READONLY → ErrAccessDenied, ONCHA notifications.
    The typed client keeps the grounded handle flow (`WriteByName`
    resolves the handle first); the raw path is reachable via `WriteRaw`.
    Tests: handler unit cases (success, wrong size, read-only, unknown,
    empty name, missing NUL), integration e2e (`WriteRaw` 0xF004), C++
    AdsLib harness checks.
7. ~~**Router `ListenAndServe` → `Start` rename.**~~ **Done 2026-12-22**
    — already in place before this request (router/roadmap.md R8):
    `Start() error` binds synchronously and serves in a background
    goroutine, `Run() error` is the blocking twin (`cmd/adsrouter`
    uses it), plus `Address()`, `Stop()`, `Name()`; `ListenAndServe` is
    gone from the code. The `ListenAndServe` signature is from the
    historical API sketch in GO-PORT-ANALYSIS.md §11 (now annotated as
    superseded).
8. **CI must fail when C++ harness tests are skipped (user,
    2026-12-22).** The Go test jobs report the C++ integration tests as
    skipped (the harness binaries are not built on those runners) and
    dorny/test-reporter annotates every skip as a failure ("mock_server
    not built; run integration/client/cxx/build.sh first …") while the
    run still passes green — a silent C++ coverage hole plus annotation
    noise the user hit repeatedly (the cxx-job build fix 21704e4 only
    silenced the C++ harness check run; the two Go-job reports still
    annotate). Design: (1) gate the `cpp_*_test.go` files under
    integration/{client,router,server} behind a `//go:build cxx` tag so
    the default Go jobs exclude them entirely — no skips, no annotations,
    honest green (the Windows job can never build the AdsLib harnesses);
    (2) the cxx job runs `go test -tags cxx ./integration/...` with all
    harnesses built, plus a guard step that fails the run if any
    `TestCpp*` test is skipped — a skip there means a harness went
    missing despite the build step, which must fail the action.
    Caveat: check the cpp test files define no helpers used by non-cpp
    tests in the same package (unused helpers are legal Go; the reverse
    is not).

## Next steps (2026-12-22)

Mirrors the Open list in Task.md, topmost first:

1. ~~**Client `ReadWrite` (atomic read+write, cmdId 0x09).**~~ **Done
   2026-12-22** — `client/readwrite.go`: `ReadWrite(group, offset,
   readSize, writeData)` (the Go counterpart of `AdsSyncReadWriteReqEx2`)
   and `ReadWriteByHandle(handle, readSize, writeData)` (atomic 0xF005
   write-then-read); unit + e2e tests green.
2. ~~**Client API parity remainder.**~~ **Done 2026-12-22** — SetState
   takes a variadic write-control data buffer (`AdsSyncWriteControlReqEx`
   counterpart), `DownloadSymbols` registers symbols client-side against
   0xF00A (shared `ads.EncodeSymbolEntries` encoder, caches cleared on
   success), and `Timeout`/`SetTimeout` get/set the per-request deadline
   (client-side, like the C++ router's timeout table); unit + ads encoder
   + e2e tests green.
3. ~~**Server handler override hooks (user suggestion, high priority).**~~
   **Done 2026-12-22** — exported `OnRead`/`OnWrite`/`OnReadWrite` hook
   fields on `Server` with the user's final signatures (uint/int, no
   tail): a non-nil hook fully serves the matching command, nil keeps the
   built-in index groups; hook errors map to ADS result codes
   (nil/`ads.NoError` = success, otherwise the code goes back to the
   client). Known limitation: without the tail a hooked server cannot
   serve the name-based index groups (see the suggestion item above).
   Unit (server/hooks_test.go) + e2e (TestClientHandlerHooks) tests
   green.
4. ~~**CLI client suggestions (user, high priority).**~~ **Done
   2026-12-22** (commit 94615b4) — `ListSymbols()`/`DataTypes()`
   accessors, `SetState(st State, ...)` state-struct form, and PLC
   STRING/WSTRING wire support. See the user suggestions above.
5. **CI fail-on-skip for C++ harness tests (user).** The Go test jobs
   skip the C++ integration tests and the reporter annotates every skip
   as a failure while the run passes green. Gate the `cpp_*_test.go`
   files behind a `//go:build cxx` tag (the default jobs exclude them —
   no skips, no annotations) and make the cxx job fail if any C++ test
   skips. See the user suggestions above.
6. ~~**BIGTYPE (struct/array) symbol support (user suggestion).**~~
   **Done 2026-12-22** — `DTBigType` symbols are accepted as raw
   little-endian memory images (any length), closing the "rich data
   types" gap (STRING/WSTRING already landed). See the user suggestions
   above.
7. ~~**Write-by-name (0xF004) (GO-PORT-ANALYSIS.md §17 gap).**~~
   **Done 2026-12-22** — name-based writes are served server-side
   (name + NUL + value in the write data). See the user suggestions
   above.
8. **Secure ADS (TLS).** `TlsConfig`/`TlsSocket` semantics are documented
   in GO-PORT-ANALYSIS.md §10/§13; the full port specification (wire format,
   trust modes, Go mapping, test plan) lives in **SECURE_ADS_SPEC.md**.
   Deep dive done 2026-12-22: topology verified router-to-router (spec §10),
   function inventory (§11), config.json design (§12), and a detailed
   difficulty-ordered implementation roadmap S1–S6 with SSC/fingerprint
   first (§13). S1–S4 are implemented (2026-12-24); the remaining gap is a full end-to-end integration test — see **Secure ADS — full integration test (future work)** below.
9. **Phase 2 remainder.** More index groups (beyond 0xF003–0xF00C), file
   access (AdsFile/SysServAccess equivalent). — SysServAccess equivalent
   done 2026-12-23 (group 240 SYSTEMSERVICE_SYSSERV_STATE + RECONFIG,
   server/sysserv.go; `adstool sysserv reconfig` verified). AdsFile done
   2026-12-23 (groups 120–123/131–133 over a jailed host directory,
   server/adsfile.go + client/adsfile.go; `adstool file` verified); jail
   hardened 2026-12-23 (symlink-aware containment against the realpath'd
   root — escaping/dangling links rejected; wrap-safe handle allocation).
   STARTPROCESS + SETNUMPROC done 2026-12-23 (group 500 over CmdWrite,
   opt-in process spawning via SetProcessSpawning / adsserver
   -enableproc; group 1200 records the shared-core count; client
   StartProcess/SetNumProc; `adstool startprocess` verified). Phase 2
   remainder COMPLETE.
10. **Phase 3.** RPC method invocation — symbol attributes +
    `InvokeRpcMethod` (GO-PORT-ANALYSIS.md §16/§17 gap; see Phase 3
    below). The typed `AdsVariable<T>`-style helpers are **subsumed** by
    the redesigned target-bound `Read`/`Write` (done 2026-12-22) and no
    longer pending.
11. **Phase 4 — Benchmarks (user suggestion).** Go vs. C++ AdsLib across
    every ADS command, small-to-big load (see Phase 4 below).
12. **MQTT bridge (optional, user decision — investigated 2026-12-22).**
    MQTT is *not* part of ADS or AdsLib (zero matches in the vendored
    reference). In the TwinCAT world it is a PLC-side IoT bridge (TF6701 TC3
    IoT Communication, `Tc3_IotBase` / `FB_IotMqttClient`, MQTT 3.1.1 + MQTT5,
    QoS 0/1/2, TLS via PSK or CA). A Go equivalent would be a **new
    app-layer service** (e.g. `cmd/` daemon mapping ADS symbols/notifications
    ↔ MQTT topics), not an AdsLib port — and it conflicts with the
    stdlib-only rule unless a minimal MQTT client is hand-rolled or a
    dependency exception is made. Not scheduled; user decides whether (and
    where) it belongs. See SECURE_ADS_SPEC.md §9.4 for the investigation
    notes.

## Secure ADS — full integration test (future work)

Secure ADS S1–S4 (self-signed/fingerprint, SharedCA, IgnoreCN, credentials) are
implemented and covered by unit/component tests in `ads/` and `router/`, but
there is **no full end-to-end integration test** yet — nothing drives a real
`client.Client` through a secure router↔router route to a real `server.Server`
and back. Closing that gap is the remaining work for 100% e2e coverage.

**Goal:** a TLS twin of `router/integration_test.go` `TestIntegrationTwoRouters`.
Secure ADS is router↔router only, so the topology is:
`client.Client` →(plain)→ RouterA →(TLS secure route via `AddRouteWithTLS`)→
RouterB ←(plain)← `server.Server`. All building blocks already exist:
`router.Start()` serves both the plain (:48898) and TLS (:8016) listeners;
`AddRouteWithTLS` (router/route.go); `writeSelfSignedCert`
(router/tls_listener_test.go); `client.NewClient`+`Connect`;
`server.NewServer`+`Register`/`Serve`.

Small steps (each independently committable):

1. **Shared test fixtures.** Extract `writeSelfSignedCert` (and add a CA-signing
   helper) plus a router-config builder (sets `TlsPort`, `Servers[].Tls`,
   `RemoteConnections[].Tls`) into a test helper usable from `integration/`.
   No production code.
2. **S1 self-signed secure route e2e.** RouterA + RouterB (both plain+TLS);
   self-signed cert on B; `RouterA.AddRouteWithTLS(B_netId, B_addr,
   {Mode: SelfSigned, Fingerprint: B_fp})`; real client → A →
   `Connect(B_netId, serverPort)` → `Read`+`Write` round-trip; assert values.
3. **S2 SharedCA leg.** A CA signs B's cert; A's route `{SharedCA, CaFile}`;
   positive case + negative case (A without the CA fails the handshake).
4. **S3 IgnoreCN leg.** Cert whose CN ≠ the target; A's route `{IgnoreCn:true}`;
   positive + negative.
5. **S4 credentials leg.** B's `Servers[].AllowedUsers = [alice]`; A's route
   `{Username, Password}`; positive + error-4 refusal on wrong/missing creds.
6. **CI wiring.** Tests live in `integration/` so `go test ./...` picks them up;
   confirm `go test -race ./integration/...` passes.
7. **Docs.** Mark S1–S4 integration coverage 100% in SECURE_ADS_SPEC.md / the
   compatibility table; S5 (PSK) and the S6 extras stay documented gaps.

## cmd/ example coverage — RPC + handler hooks (Beckhoff C# parity)

The example mains (`cmd/adsclient`, `cmd/adsserver`) demonstrate the
client/server API end to end. Two library features that mirror real
Beckhoff C#/.NET APIs still lack a runnable example in the mains; add them
in this order, each grounded in the real Beckhoff feature first:

1. **RPC method invocation.** Server: `RegisterRpc2` hosts a method on
   a symbol; client: `InvokeRpcMethod` calls it. Grounded in the real .NET
   API — `TcAdsClient` implements `ITcAdsRpcInvoke` (TwinCAT.Ads.dll) and
   `InvokeRpcMethod` is a method call on a PLC object
   (GO-PORT-ANALYSIS.md §16). Example: the server registers
   `MAIN.calc.Sum(a, b DINT)`; the client calls
   `InvokeRpcMethod("MAIN.calc", "Sum", int32(3), int32(4))`.
2. **Handler override hooks.** Server: set `OnRead`/`OnWrite`/`OnReadWrite`
   to take over the matching command. Grounded in the real C# API —
   `TwinCAT.Ads.Server.AdsServer` exposes `protected virtual
   OnReadAsync`/`OnWriteAsync`/`OnReadWriteAsync` that derived servers
   override (an un-overridden indication returns DeviceServiceNotSupported
   0x701); the Go fields are the composition equivalent.

Both are now covered by runnable examples and tests. The RPC example
lands in `cmd/adsserver` (RegisterRpc2 `MAIN.calc.Sum`) and
`cmd/adsclient` (InvokeRpcMethod). The hooks example landed later as a
two-family design (2026-12-24, commits c1f9b13/c52ba94/26f4449): the
raw `OnRead`/`OnWrite`/`OnReadWrite` keep the index-group/offset domain,
and a new symbolic family `OnReadBySymbol`/`OnWriteBySymbol`/
`OnReadWriteBySymbol(name, …)` serves value-by-name (IGrpSymValByName)
through `s.Table()` — the earlier "hooks don't see the name tail"
limitation is gone; name→handle, symbol-info and version groups keep
their built-in shapes. `cmd/adsserver` installs the symbolic hooks
unconditionally (value access by name; everything else built-in).

## CI / release pipeline (2026-12-22)

Added `.github/workflows/ci.yml` and `.github/workflows/release.yml`:

- **ci.yml** runs on pushes to `main`, on pull requests, and as a reusable
  workflow (`workflow_call`). Job `test` runs the full gate on a
  `ubuntu-latest` + `windows-latest` matrix: gofmt and staticcheck (Linux
  only), `go vet`, `go build`, and the test run
  (`go test -json -race -count=1 ./...`, published as a test-report check
  run — see "Pipeline fixes" below). Job `cxx` (Linux) checks out the ADS
  submodule (`third_party/ADS/`), builds the vendored AdsLib via cmake plus
  the mock_server / AdsLib clients (`integration/router/cxx/build.sh`,
  `integration/server/cxx/build.sh`) and the client harness's
  mock_server (`integration/client/cxx/build.sh`, commit 21704e4) and
  re-runs `./integration/...` so the C++-driven harnesses no longer skip
  themselves. The Windows matrix covers the Go suite only (the C++
  harnesses are bash/g++ scripts).
- **release.yml** triggers on `v*` tags: it runs the whole CI gate via
  `workflow_call` and only when green builds `adsclient`, `adsrouter` and
  `adsserver` for `linux/amd64`, `linux/arm64` and `windows/amd64`
  (`CGO_ENABLED=0`), packages them per platform (tar.gz / zip), and creates
  the GitHub release with generated notes (`gh release create`). First
  release: `git tag v0.1.0 && git push origin v0.1.0`.

### Pipeline fixes (2026-12-22)

The first pipeline run (f02dbb0) failed before most tests could run; the
fixes landed in 72abf14 and a follow-up:

- **Windows checkout died on `ads/nul.go`**: "nul" is a reserved device
  name on Windows, so git refuses the path ("invalid path", exit 128) and
  the windows-latest job never started. Renamed to `ads/nulstring.go`
  (+ `nulstring_test.go`); no code change.
- **C++ job built against an empty `ADS/`**: the vendored reference was
  committed as a gitlink with no `.gitmodules` mapping, so CI checked out
  an empty directory and cmake found no CMakeLists.txt. Added
  `.gitmodules` (Beckhoff/ADS @ 8642936, the tip of its master) and
  `submodules: recursive` on the cxx job.
- **Windows `go vet` import collision**: with the submodule directory
  present, the case-insensitive Windows filesystem made the `ADS/` and
  `ads/` directories collide — `go vet ./...` rejected the tree with
  "case-insensitive import collision" between `.../TwinCAT/ads` and
  `.../TwinCAT/ADS`. Moved the submodule to `third_party/ADS/` (folded
  paths no longer collide); this also unblocks any Windows clone running
  `go build`/`go test ./...`. All references (build scripts, docs) updated.
- Bumped actions/checkout and actions/setup-go to v7 (the v4/v5 Node 20
  runtime is deprecated on the runners).
- **Windows bind-conflict test matched the wrong errno**: the first
  attempt matched the error *message* (Linux-only wording), the second
  `errors.Is(err, syscall.EADDRINUSE)` — but on Windows that constant is
  a synthetic APPLICATION_ERROR-range value no syscall returns; a real
  bind conflict is winsock's `WSAEADDRINUSE` (Errno 10048). The test now
  matches either constant (`isAddrInUse`).

**Test reporting (JUnit-style)**: both test jobs now run
`go test -json -race -count=1 ./...` and publish the stream with
`dorny/test-reporter@v3.3.1` (golang-json reporter) as a check run on the
commit — every test case listed with pass/fail/skip and duration (the
reporter's `list-tests: all` default), plus annotations for failures.
The reporter runs even when tests fail, so the check run shows exactly
which ones broke; the release pipeline's calling job grants
`checks: write` so the reports also work in the release context. One
trap worth recording: since v2 the reporter's `use-actions-summary`
defaults to `true`, which writes the report into the *job summary* only
and creates **no check run** — the steps must set
`use-actions-summary: false` to get the check-run report (this is why
the first reporter wiring published nothing).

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

### Milestone 4 — Full Client API Validation
Comprehensive end-to-end tests: start a `router` and `server` in-process,
connect a `client`, exercise all public API methods (READ/WRITE/STATE/INFO),
and verify that the `server`'s internal symbol table is updated correctly.
**Exit:** `go test ./client` and `go test ./integration/client` achieve $>90\%$
statement coverage.

### Milestone 5 — Symbol Parity Completion
Implement the remaining symbol index groups required by the standing directive
(the S3 gaps): `IGrpSymInfoByName` (0xF007), `IGrpSymVersion` (0xF008), and
`IGrpSymDownload` (0xF00A).
**Exit:** All three groups are served by the server and verified by integration
tests.

### Milestone 6 — CLI Polish
`cmd/adsrouter`, `cmd/adsserver`, `cmd/adsclient` with flags
(`--netid`, `--listen`, `--route`, `--name`, `--value`, …); clean error output.

### Phase 2
- Notifications: **done** — server-side ADD/DELDEVICENOTE + DEVICENOTE push
  (`server/notification.go`); client `Notifications(name, transMode,
  cycleTime) (uint32, <-chan ads.Sample, error)` + `DelNotification`
  (`client/notify.go`; deviations from the sketch documented in
  client/roadmap.md).

### Phase 3 — Advanced Features
- RPC Method Invocation (`InvokeRpcMethod`) — symbol attributes & RPC handler
  (investigation: GO-PORT-ANALYSIS.md §16, server/roadmap.md Phase 3).
  **Done 2026-12-23 (client + server + unit/e2e tests):** server-defined
  wire convention — `IGrpRpcCall` (0xF00D, CmdReadWrite: NUL-terminated
  symbol path + method name + length-prefixed encoded arguments in the
  write data; length-prefixed return value + OUT parameters in the read
  data) and `IGrpRpcMethodInfo` (0xF00E, CmdRead: the method's parameter
  declarations `{retDataType, retSize, inCount, (dataType, size)…}` so the
  client can encode arguments, mirrors browsing `IRpcMethod.Parameters`).
  Shared codecs `ads.RpcEncodeParam`/`RpcDecodeParam` (fixed types via
  EncodeValue, STRING/WSTRING via the PLC buffer codecs, BIGTYPE the raw
  image). Server registration: the public API is `RegisterRpc2(s, symbolPath,
  methodName, fn)` (2026-12-24) — it reflects over `fn`'s signature to build the
  parameter declarations and invoke shim, so callers never touch the manual
  `RpcMethod`/`RpcParam`/`RegisterRpcMethod` (now unexported internal details;
  they still back the wire path and the internal string/OUT/void tests). The
  symbol the method belongs to must exist in the table (a real runtime resolves
  the symbol path first); `*ads.Error` from the handler carries its code to the
  client.
  Client: `InvokeRpcMethod(symbolPath, methodName, in...) (ret, out, err)`
  with a cached 0xF00E declaration (invalidated on ErrSymbolNotFound,
  cleared with the port caches). TCCOMIFACEPTR flag enforcement left as
  future work (the registry is authoritative).
  **Extended scope (user, 2026-12-22), in this order:** RPC call support
  first, then complete string-type support, array support, and struct
  support — unit tests for all. Grounding: TwinCAT ADS .NET
  `InvokeRpcMethod(symbolPath, methodName, inParameters)` → return value;
  PLC methods carry `{attribute 'TcRpcEnable'}`; all `VAR_INPUT` parameters
  required; method visibility does not affect external callability; OUT
  parameters ride the outSpecifiers overloads. AdsLib has no RPC, so the
  wire format is a documented server-defined convention (like write-by-name
  0xF004), extensible toward real-target verification later.
- String-type support complete (user priority order item 2, 2026-12-22).
  **Done 2026-12-23:** audit found STRING/WSTRING already first-class
  across the stack — PLC buffer codecs (ads/plcstring.go: Latin-1 / UTF-16LE
  with NUL termination, surrogate pairs, overflow rejection), typed client
  Read/Write (Go string ⇄ whole buffer), symbol upload/download blobs
  (variableSize rules), RPC parameters (0xF00D/0xF00E), CLI formatting,
  e2e typed-IO tests. Remaining gaps closed: STRING/WSTRING device
  notification e2e test (ONCHA samples carry the whole NUL-terminated
  buffer and decode back to the Go string; unchanged-buffer writes push
  nothing), STRING/WSTRING samples in the adsserver demo table (with a
  typed-read lifecycle check), and the stale "no encode/decode yet" note in
  server/roadmap.md corrected.
- Array support (user priority order item 3, 2026-12-22).
  **Done 2026-12-23:** fixed-size arrays are BIGTYPE symbols whose wire
  image is a contiguous little-endian concatenation of the elements (what a
  real TwinCAT runtime reports); typed whole-array IO maps a Go slice of
  element values to and from that image — `ads.ArrayElemSize` /
  `EncodeArrayValue` / `DecodeArrayValue` (ads/arr.go, fixed-size element
  types only), `SymbolTable.AddArraySymbol` + `Server.AddArraySymbol` /
  `AddReadOnlyArraySymbol` (server/array.go), client `ReadArray(name,
  elemDT)` / `WriteArray(name, elemDT, values)` (client/array.go, BIGTYPE
  exact-size rule enforced client-side). Element type is explicit at the
  API level — the wire carries no element-type metadata, mirroring the C++
  caller declaring `std::array<T, N>` (AdsLib example.cpp); single-element
  access stays available through flattened `name[i]` symbols. Arrays of
  STRING/WSTRING/BIGTYPE (variable-size elements) are future work. Typed
  array RPC parameters ride BIGTYPE: encode with `EncodeArrayValue` first
  (noted in ads/rpc.go). Tests: ads codec round-trips for every fixed
  element type + error cases, server registration (image layout, wire
  read/write, read-only rejection, error codes), client scripted-fake
  (decode, cache, type/size/count rejections before wire traffic), e2e over
  real TCP (DINT + BOOL arrays, flattened element access, error paths).
- Struct support (user priority order item 4, 2026-12-22).
  **Done 2026-12-23:** a struct is one BIGTYPE symbol whose wire image is
  the **packed** little-endian concatenation of its field encodings in
  declaration order — no alignment padding. That is a server-defined
  convention (like RPC 0xF00D and write-by-name 0xF004): a real TwinCAT
  target may pad fields, but the symbol table carries no type definition, so
  the Go server and client agree on the packed layout. The field layout is
  declared in Go, not on the wire — `ads.StructField{Name, DataType, Size}`
  (Name is for diagnostics/correspondence only; Size is the STRING/WSTRING
  buffer, ignored for fixed types) — mirroring how the array element type is
  explicit at the API level. Typed whole-struct IO: `ads.StructFieldSize` /
  `EncodeStructValue` / `DecodeStructValue` (ads/struct.go, built on the
  shared `RpcEncodeParam`/`RpcDecodeParam` codec, so fields may be any
  fixed-size type or STRING/WSTRING; BIGTYPE/VOID/nested-composite fields are
  rejected — future work), `SymbolTable.AddStructSymbol` +
  `Server.AddStructSymbol` / `AddReadOnlyStructSymbol` (server/struct.go),
  client `ReadStruct(name, fields)` / `WriteStruct(name, fields, values)`
  (client/struct.go, BIGTYPE exact-size rule enforced client-side).
  Single-member access stays available through flattened `name.field`
  symbols. Tests: ads codec (packed-image layout, round-trips, truncated /
  oversized / composite-field errors), server registration (image layout,
  wire IO, read-only rejection, error codes), client scripted-fake (decode,
  cache, type/size/count rejections before wire traffic), e2e over real TCP
  (mixed + WSTRING structs, flattened member access, error paths).
- **AdsTool integration point (user, 2026-12-22):** done 2026-12-23 —
  the vendored C++ AdsTool (Beckhoff's official CLI client) joins the
  integration harness as an independent external client against the Go
  server/router: build.sh step 3 builds it directly against the prebuilt
  `libAdsLib.a` (no cmake target), and `cpp_adstool_test.go` drives its
  real command grammar (state/var/raw/plc) through router→server —
  READ_STATE, 0xF003/0xF005 typed IO + error rejections, raw index-group
  read/write/read-write, and the plc family over the 0xF00C/0xF00B symbol
  upload (AdsSymbolEntry layout wire-verified) incl. BIGTYPE whole-buffer
  writes. `netid` stays untestable (UDP 48898 vs the TCP-only Go router —
  router-side gap); addroute/--tls-* out of scope (Secure ADS held). See
  Task.md.
- Secure ADS (TLS) — spec + deep dive + S1–S6 roadmap in
  **SECURE_ADS_SPEC.md**; HELD by user 2026-12-22 (RPC + rich types take
  precedence), no code until unheld.
- More index groups, file access. SysServAccess equivalent done 2026-12-23
  (group 240 + RECONFIG, server/sysserv.go); AdsFile done 2026-12-23
  (groups 120–123/131–133, server/adsfile.go + client/adsfile.go,
  `adstool file` verified; jail symlink-hardened 2026-12-23);
  STARTPROCESS + SETNUMPROC done 2026-12-23 (group 500 opt-in spawning +
  group 1200, `adstool startprocess` verified) — Phase 2 remainder
  COMPLETE. (The
  typed `AdsVariable<T>`-style helpers are subsumed by the redesigned
  target-bound `Read`/`Write`, done 2026-12-22.)

### Phase 4 — Benchmarks (Go vs C++ AdsLib)

Benchmark the Go stack against the vendored C++ AdsLib reference
(`third_party/ADS/`) across the full ADS command set, sweeping load from
small to big, and record the numbers. Purpose: measure where the port
stands vs. C++ and catch performance regressions.

- **Location:** a dedicated top-level `benchmark/` folder — all benchmark
  tests live there, nothing benchmark-related in the default test gate.
- **Harness:** `benchmark/` — one shared symbol table and one server (the
  Go `server` package; the C++ mock_server for wire-level parity checks),
  driven by two clients from the same script: the Go client (`client`
  package) and an AdsLib-based C++ client (built like the existing
  harnesses — cmake + vendored AdsLib). Same machine, same payloads, same
  command sequence; results land in a checked-in table (ops/s + latency
  p50/p99 per command per load step).
- **Commands:** everything the server serves — READ_DEVICE_INFO,
  READ_STATE, WRITE_CONTROL, READ, WRITE, READ_WRITE, the symbol groups
  0xF003–0xF00C (read/write by name and handle, symbol info/version,
  download) and notification ADD/DEL + DEVICENOTE push throughput.
- **Load sweep (small → big):** payload sizes 1 B → 64 B → 1 KiB →
  64 KiB → 1 MiB per request, and client concurrency 1 → 4 → 16 → 64
  with a request-rate sweep at each step; warmup runs excluded, fixed
  measured window, `-race` off (benchmarks are separate from the
  correctness gate).
- **In-process Go benchmarks too:** `testing.B` microbenchmarks (frame
  encode/decode, symbol lookup, router dispatch, handler paths) for
  micro-level regressions, also under `benchmark/` — these can run in CI
  as an opt-in job.
- **Exit:** harness scripts + a results table checked in; benchmark runs
  stay opt-in (never part of the default `go test ./...` gate).

**Status (2026-12-23): COMPLETE.** The `benchmark/` harness is built: a Go
driver + an AdsLib-based C++ client over one shared router/server/symbol-table
fixture, walking the identical command sequence and payloads on both sides
(fixed commands + notify_push + size-swept read/write/read-write by handle and
name, 1 B → 1 MiB × concurrency 1 → 64). Wire parity is exact — the C++ client
builds custom AdsLib `AmsRequest` frames (the public C API can't express the
name-tail READs 0xF004/0xF009) with one `AmsRouter` per worker for correct push
routing. Results are checked in (`benchmark/results/latest.csv`, 280 rows, zero
errors): the Go stack sustains ~90–104% of AdsLib throughput across every
command (only gap: 64 KiB–1 MiB writes at conc=64, a payload-copy cost). Ten
in-process `testing.B` microbenchmarks sit behind the `benchmark` build tag.
Benchmarks stay opt-in — never in the default `go test ./...` gate. Details:
Task.md Phase 4 + `benchmark/README.md`.

## Design decisions (RESOLVED 2026-12-21, amended 2026-12-22)
1. **Port registration** (router R6 / server S5): **statically declared.**
   The router is configured from a JSON file (format below); the server's AMS
   port is declared statically — via its `-port` flag, never allocated or
   inferred at runtime. Binding mechanism on connect: a small private
   registration frame (see router R6) — the port *value* always comes from
   the declaration, never from dynamic allocation. Amendment (2026-12-22):
   `cmd/adsserver` has **no config file** — flags only (`-port`, `-name`),
   and it always dials the router on localhost (127.0.0.1:48898); the
   router's NetId is learned from the registration response, so the server
   needs no router identity configured. A register request with port 0
   registers the conn as a *client* (router R6).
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
github.com/PeterZerlauth/TwinCAT
├─ go.mod                  (module github.com/PeterZerlauth/TwinCAT)
├─ roadmap.md              (this file — master plan)
├─ GO-PORT-ANALYSIS.md     (C++ analysis, all files)
├─ ads/                    (protocol package + roadmap.md)
├─ router/                 (router service + roadmap.md)
├─ client/                 (sync client + roadmap.md)
├─ server/                 (ADS server + roadmap.md)
├─ benchmark/              (Phase 4 — Go vs C++ AdsLib benchmark tests)
├─ cmd/
│  ├─ adsrouter/main.go
│  ├─ adsserver/main.go
│  └─ adsclient/main.go
└─ third_party/ADS/       (C++ reference clone, not built)
```
## Review follow-ups (2026-12-21, verify later)

Findings from the code review of `a6ad47a..907f411` (ads, router,
integration). Nothing blocks the current milestones; verify/fix in a later
pass. **All six resolved (2026-12-22)** — see each item's "Resolved" note.

1. **[router] `DelRoute` vs. in-flight dial — conn leak** (`router/route.go`).
   C++ `AmsRouter::DelRoute` waits for in-flight connection attempts
   (`AwaitConnectionAttempts`, AmsRouter.cpp:125); Go's `DelRoute` does not:
   a `DelRoute` during `rt.dialing` leaves the eventually dialed conn
   orphaned (never closed, `readLoop` keeps running). Library-consumer-only
   race (cmd/adsrouter never calls DelRoute).
   → Fix: wait on `rt.dialCh` in `DelRoute`, or check a `closed` flag in
   `ensureConn` before storing the conn. Verify: concurrent
   AddRoute/DelRoute test under `-race`.

   Resolved (2026-12-22): `route` carries a `closed` flag; `close()` sets
   it, and `ensureConn` rejects at the loop top and drops the orphaned conn
   dialed after `DelRoute` (chosen over waiting on `dialCh`, which could
   return a conn `DelRoute` is about to close). Verified by
   `TestDelRouteDuringDialDropsOrphanConn`, `TestEnsureConnAfterRouteClose`
   and `TestAddDelRouteConcurrent` under `-race` (`router/route_test.go`).

2. **[router] `AddRoute` silently ignores a different gateway for an existing route**
   (`router/route.go`). C++ returns `ROUTERERR_PORTALREADYINUSE` when the
   existing route points elsewhere (AmsRouter.cpp:54-63); Go just does `rt.refs++`
   and keeps the old gateway. Decide: match C++ (error) or keep lenient reuse
   and document it. Verify: unit test re-pointing a route.

   Resolved (2026-12-22): matches C++ — `AddRoute` now errors ("route to
   %v already exists via %s (delete the old route first)") when an existing
   route points at a different gateway, without incrementing refs. Verified
   by `TestAddRouteGatewayMismatch` (`router/route_test.go`).

3. **[router] data frames after `CmdClosePort` dispatch with `src.port = 0`**
   (`router/register.go`). `closePort` clears `conn.port` but nothing rejects
   subsequent data frames; two port-0 conns can collide on
   `pendingKey{port: 0, invokeId}` (cross-delivery of responses). Requires a
   misbehaving client. → Guard: non-control frame with `src.port == 0` →
   `sendError(ErrPortNotRegistered)`. Verify: unit test sending a data frame
   after close.

   Resolved (2026-12-22): `handleFrame` rejects data frames from non-route
   conns with `src.port == 0` via `ErrPortNotRegistered` (route conns, which
   legitimately run port 0, are exempt via the new `amsConn.isRoute` flag);
   `deliverPush`'s H4 source check is now `isRoute`-based, closing the
   cleared-port loophole. Verified by `TestHandleFrameRejectsPortZeroConn`
   and `TestHandleFrameRouteConnExempt` (`router/dispatch_test.go`).

4. **[router] port-pool exhaustion closes the conn silently**
   (`router/listener.go`). Client sees a bare TCP close instead of 0x0508;
   the lazy-alloc 0x0508 path in `openPort` is unreachable for real inbound
   conns (eager allocation at accept). → Document as a known limitation here
   + log the rejection. Verify: unit test filling the pool.

   Resolved (2026-12-22): `serveConn` logs the rejection through the new
   `Router.logf` helper and documents the known limitation (bare TCP close,
   not 0x0508) in its doc comment. Verified by `TestServeConnPoolExhaustion`
   (`router/port_test.go`).

5. **[trivial]** `router.isClosing` is dead code; `normalizeGateway`
   (`router/route.go`) misclassifies IPv6 literals (`fe80::1`). One-line
   fixes when convenient.

   Resolved (2026-12-22): `isClosing` was already removed in an earlier
   pass; `normalizeGateway` now uses `net.SplitHostPort` (stripping
   surrounding brackets) so IPv6 literals normalize to `[fe80::1]:48898`.
   Verified by the extended `TestNormalizeGateway` (`router/config_test.go`).

6. **[integration, informational]** `cxx/mock_server.cpp`: `readFrame` does
   not skip leftover bytes of a too-short frame (unreachable from the Go
   router); `handleRead` `data.resize(want)` can `bad_alloc` on a hostile
   length; `m_NetIdStr` unused. Test-double only — fix opportunistically.

   Resolved (2026-12-22): `readFrame` consumes the leftover bytes of a
   too-short frame (best-effort resync) and rejects frames above 10 MiB
   instead of allocating them; `handleRead` clamps hostile read lengths to
   10 MiB; `handleWrite`'s length check is overflow-safe
   (`len <= payload.size() - 12`); `m_NetIdStr` is used in the startup log.
   Verified: `g++ -std=c++14 -Wall -Wextra` compile plus a wire smoke test
   (too-short-frame resync followed by a READ_DEVICE_INFO round-trip).
