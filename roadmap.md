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
  are implemented (2026-12-24) and the full end-to-end integration test is
  done (2026-12-25: `integration/router/tls_test.go`).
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

## Next steps (2026-12-22)

1. **MQTT bridge — decided out of scope (2026-12-28).** Not part of ADS or
   AdsLib (zero matches in the vendored reference); Beckhoff's MQTT is the
   separate PLC-side product TF6701 / `Tc3_IotBase`, in IEC 61131-3
   Structured Text, not C++. A Go bridge would be greenfield with no AdsLib
   reference to port or verify against — **not planned**.

## Comment rework — HIGH priority (2026-12-26)

**Status: DONE — sweep committed (7e22e25, pushed); all gates green, comments-only proven.**

Rework ALL code comments to the new house style (AGENTS.md "Key
conventions"): **LSP-tooltips only — max 2 lines, ~50 chars wide, first
line stands alone.** No essays, no wire-format tables in prose, no log
transcripts, no step-by-step narration.

1. **[ALL] Sweep every package** (`ads/`, `client/`, `server/`, `router/`,
   `integration/`, `cmd/`): package docs, exported-symbol docs, and inline
   comments → ≤2 lines, ≤~50 chars. Keep the FIRST sentence of each exported
   doc (LSP hover) complete and self-contained; delete the rest or move
   rationale to this roadmap / docs/.
2. **[ads] portconnect.go**: header block (wire-format table) → 2-line
   summary; the byte layout belongs in the test, not the doc.
3. Verify: `gofmt -l .` + `go vet ./...` + `go test -race -count=1 ./...`
   after the sweep (comments only — no behavior change).

## Connect alignment to AdsLib — HIGH priority (2026-12-26)

User directive: align the client connect flow to the C++ AdsLib and
execute. Verification ("check that") results:

- **Go client (current, committed 27dab26):** port and NetId always come
  from the router — `portConnect()` (8B request → 14B response: router
  NetId + assigned port 30000–30127); `Connect("", port)` falls back to
  the router NetId. Matches the user's model and the real TwinCAT router
  (Windows-verified).
- **Vendored standalone AdsLib (third_party/ADS):** differs — picks the
  port locally (30000 + first-free, no wire handshake) and stamps the
  client's OWN NetId (IP-derived or SetLocalAddress); never learns a
  NetId from the router. Harness-only variant; the Go router also serves
  it (self-claimed SourcePort preserved; TestAdsLibStyleSourcePortPreserved).
- **Real TwinCAT (user-verified, Windows):** speaks the PortConnect
  handshake — router assigns the port and returns its NetId. This is the
  model the user wants ("port always from router").

### Decision

Keep the PortConnect wire behavior (matches real TwinCAT + the user
model). Do NOT switch to standalone-AdsLib local-port selection — that
would be a breaking wire change needing Windows re-verification and
contradicts "port always from router".

### Items

1. [x] Verify the client gets NetId + port from the router (code read:
   client.go portConnect/Connect) — confirmed.
2. [x] Document the standalone-AdsLib vs real-TwinCAT discrepancy — this
   section.
3. [ ] Windows re-verification: `go test -tags realtc ./integration/realtc/`
   against the live PLC (user runs; suite covers all commands).
4. [ ] If standalone-AdsLib semantics (local port, own-NetId source) are
   ever wanted: separate BREAKING change + Windows re-verify.

## Client transport rework — bugs & fix roadmap (2026-12-26)

**Status: items 1–17 DONE — client (27dab26), router + integration (c094219),
roadmap amendment (3cd5e0e). Item 18 (real-TwinCAT re-verify) pending — manual
Windows task for the user.**

The manual Windows-debugging commits (`8bbb8a0`, `3359ec5`, `02519ae`) rewrote the client
transport from async (readLoop + response channel) to synchronous write-then-read, and
replaced `Connect`/`GetHandle`. The new `Connect` hand-crafts an 8-byte **PortConnect**
handshake that **works against real TwinCAT** (verified: RX `C0 A8 38 01 01 01 3D 80` →
NetId `192.168.56.1.1.1`, port `32829`), but it broke the Go stack: that frame is not a
valid AMS/TCP full frame, so the Go router/server never parse it and **every integration
test now hangs or fails at connection setup** (`go test ./integration/client/` times out
at 600s with `server.Serve` parked in `ads.DecodeFrame`).

**Decisions (user, 2026-12-26):** keep the new `Connect`/PortConnect handshake; restore
readLoop/async transport for push demultiplexing. The public client API stays
synchronous/blocking (ground rule) — the readLoop is internal demultiplexing, not an async
API. **Scope = (b): remove `CmdOpenPort` entirely.** PortConnect becomes the only
port-open mechanism: the Go router drops the `CmdOpenPort`/`CmdClosePort` control plane and
handles the 8-byte PortConnect frame; the client drops `OpenPort()` and unifies `Dial`/
`Connect` on PortConnect; the ~15 mocks/tests are rewritten to PortConnect. **Amended
(user, 2026-12-26): all C++ harnesses are kept** — AdsLib investigation showed real AdsLib
never speaks `CmdOpenPort` (it opens ports locally, no wire handshake), so dropping the
control plane cannot break the C++ harnesses. `CmdRegisterPort` (server registration) is
kept.

### A. Client transport — `client/client.go`

1. **[client] Restore the async `request` (channel-based).** The rewrite made `request` do
   a synchronous `io.ReadFull` on `c.conn`, which races the `readLoop` for every response
   → `Dial`'s own `OpenPort` starves and times out at `DefaultTimeout` (5s):
   `client dial: client: read TCP header: ... i/o timeout`. → Fix: revert `request` to
   encode → write → wait on `c.resp` for the frame whose `InvokeId` matches (bounded by
   `c.timeout`). Keep `readLoop` the single reader (`CmdDevNote` → `dispatchPush`,
   everything else → `c.resp`). Verify: `TestClientRoundTrip`, `go test -race ./client/`.

2. **[client] `DecodeFrameBody` (new exported helper) was only needed by the sync path.**
   → Check callers; remove or keep as a codec utility. Verify: `go build ./...` + `go vet`.

3. **[client] `request` reads `c.conn`/`c.netId`/`c.port`/`c.timeout` without a `stateMu`
   snapshot** (the old code snapshotted under the lock) → data race. → Fix: snapshot under
   `stateMu` before writing. Verify: `go test -race ./...`.

4. **[client] The rewrite dropped the `port == 0 && !isControlCmd` → `ErrPortNotOpen`
   guard.** → Re-evaluate: restore it (sending data on an unopened port is a client bug)
   or document the removal.

5. **[client] Remove the ungated `log.Printf("[ADS] ...")` debug noise** from `client.go`,
   `readwrite.go`, `symbol.go` (repo convention: no logging framework, plain `error`
   returns). Verify: `grep -rn "log.Printf" client/` is clean.

### B. Client `Connect` — keep the handshake, fix the bugs

The PortConnect handshake itself is kept (it works against real TwinCAT). Fix the
surrounding bugs:

6. **[client] Hardcoded `127.0.0.1:48898`.** Ignores `Dial`'s router address → breaks
   custom-port routers and every integration test (ephemeral router ports via
   `NewRouterWithNetId(netID, "127.0.0.1:0")`). → Fix: store the router address on the
   client (set by `Dial`, default `48898`) and dial that. Verify: integration test against
   an ephemeral router.

7. **[client] Discards the target NetId (`_ = nid`) and always targets the router's
   NetId** → wrong for any remote device. → Fix: `targetAddr.NetId = nid` when `netId !=
   ""`, else the router's NetId. Verify: test with a non-empty remote NetId.

8. **[client] No read deadline on the 14-byte handshake `io.ReadFull`** → permanent hang
   if the router doesn't answer (reproduced: hangs forever against a non-responding
   listener). → Fix: `SetDeadline(now + c.timeout)` around the handshake read. Verify: a
   test against a silent socket times out instead of hanging.

9. **[client] Writes `c.netId`/`c.port`/`c.conn` before taking `stateMu`** → data race. →
   Fix: set all connection fields under `stateMu`. Verify: `go test -race ./...`.

10. **[client] Doesn't close the previous conn** → leak on `Dial`+`Connect` (two conns,
    the first orphaned with its readLoop). → Fix: close any existing conn before replacing
    it. Verify: no goroutine/conn leak.

11. **[client] Starts no `readLoop` on the new conn** → device-notification pushes
    (`CmdDevNote`) are never dispatched (Notifications channels stay empty), and a stray
    push interleaving between sync requests corrupts the next request (InvokeId mismatch).
    → Fix: `go c.readLoop(conn)` after the handshake. Verify: notification-delivery
    integration test.

12. **[client] Remove the debug log block** (the "Refactor, because it was not working on
    windows" comment + captured TX/RX hex) **and the `log.Printf` calls** added during
    Windows debugging.

### C. Router — PortConnect only; remove `CmdOpenPort`

13. **[router] Make the Go router speak the PortConnect handshake as its only port-open
    mechanism.** The 8-byte request `00 10 02 00 00 00 00 00` is not a valid AMS/TCP frame
    (`ads.DecodeFrame` reads `tcpLen = LE32(bytes[2:6]) = 2 < 32`, skips 2 bytes, resyncs →
    never sees a port-open → no response → client hangs). → Fix: detect the PortConnect
    request in the router's frame reader (before `ads.DecodeFrame`) and reply with the
    14-byte response `[uint16 0x1000][uint32 len=8][NetId 6B][uint16 port]`, allocating a
    port from 30000–30127. Verify: a Go-client `Connect` against the Go router completes and
    gets a usable port.

14. **[router] Remove the `CmdOpenPort`/`CmdClosePort` control plane** (`router/register.go`
    `isControlFrame`/dispatch + `router/port.go` allocation) — PortConnect replaces it. Keep
    `CmdRegisterPort` (server registration). **All C++ harnesses stay** (user decision):
    AdsLib investigation shows `AdsPortOpenEx` picks ports locally (30000+first-free) and
    sends no handshake, so PortConnect detection is strictly request-triggered (peek) and
    additive — AdsLib clients are unaffected, and the router already preserves their
    self-chosen `SourcePort` on responses. Verify: `router/port_test.go`
    (TestOpenPortControl/TestOpenPortExhaustion) rewritten to PortConnect; the C++ job stays
    green for all harnesses.

### D. Integration coverage, cleanup & verification

15. **[integration] Rewrite the ~15 mocks/tests to PortConnect and add coverage for the
    paths that had undetected bugs:** `startTCPRouter`/`newOpenFakeClient` + the ~15
    `c.OpenPort()` call sites (`client/api_test.go`, `router/port_test.go`,
    `integration/router/router_test.go`, `integration/client/client_test.go`); plus
    `Dial`/PortConnect round-trip, notification delivery (server push → client channel), and
    remote-target addressing (non-local NetId). Plus a new cxx interop test: **Go client →
    Go router → mock_server.cpp** (C++ far end), exercising all ADS commands the mock
    supports — the user's compatibility goal; a real C++ router does not exist (AdsLib is
    client-only), so real-TwinCAT interop stays a manual/Windows test.

16. **[integration] Clear the test-environment hazards before re-running:** the stray
    `client.test` listener on `127.0.0.1:48898` (leftover test binary) and any hung
    `go test` jobs — both cause spurious hangs.

17. **[ci] Full verification gate:** `gofmt -l .` · `go vet ./...` ·
    `golangci-lint run` · `go test -race -count=1 ./...` · C++ harness — all cxx harnesses remain (item 14):
    `./integration/{router,server,client}/cxx/build.sh` then
    `go test -tags cxx -race -count=1 ./integration/...`.

18. **Re-verify against real TwinCAT** — moved to the end of this roadmap
    (final open item in the First release checklist); a manual Windows task
    the user runs, not doable from the sandbox.

## CI / release pipeline (2026-12-22)

Added `.github/workflows/ci.yml` and `.github/workflows/release.yml`:

- **ci.yml** runs on pushes to `main`, on pull requests, and as a reusable
  workflow (`workflow_call`). Job `test` runs the full gate on a
  `ubuntu-latest` + `windows-latest` matrix: gofmt, staticcheck and
  golangci-lint (Linux only), `go vet`, `go build`, and the test run
  (`go test -json -race -count=1 ./...`, published as a test-report check
  run). Job `cxx` (Linux) checks out the ADS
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
  release: `git tag v0.1.0 && git push origin v0.1.0`. Superseded
  2026-12-27: both workflows are manual-dispatch only (`eacc4ea`); the
  project stays in pre-release (see First release checklist).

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

## Router default settings — zero-config (implemented 2026-12-28)

User request: when no config is selected for the router, fall back to
defaults instead of refusing to start — a zero-config router. **Done
2026-12-28:** `NewRouter` treats a missing config file as zero-config
(`ParseConfig("{}")` for the port defaults + `applyDefaults` for the
hostname Name); `validate()` no longer requires `AmsRouter.NetId` — an
empty NetId stays zero and `bind()` derives it from the host at Start
(existing path). Tests: `TestNewRouterZeroConfig`,
`TestNewRouterSparseConfig`, `TestRouterZeroNetIdDerivesAtStart`.

Defaults to apply when the config (or a field) is absent:

- **Name** — the local hostname (`os.Hostname()`) when `AmsRouter.Name` is
  empty (today an empty Name only omits the log prefix).
- **NetId** — the host's first non-loopback IPv4 address + `.1.1` (TwinCAT
  convention). The derivation already exists — `deriveNetId` /
  `netIdFromIPv4` in `router/netid.go`, already used by `bind()` for
  programmatic routers — so the plan is to use it as the default when
  `AmsRouter.NetId` is empty and drop the "NetId is required" error.
- **TcpPort** — the default AMS/TCP router port 48898 (`DefaultTcpPort`);
  already applied when `TcpPort` is 0. (TlsPort already defaults to 8016;
  Secure ADS stays off unless configured.)

Effect: `cmd/adsrouter` starts with no (or a sparse) config file. Edge
case: with no non-loopback IPv4 the NetId cannot be derived, so startup
must still fail with a clear error (or take an explicit identity via
`NewRouterWithNetId`).

## File layout (target)
```
github.com/PeterZerlauth/TwinCAT
├─ go.mod                  (module github.com/PeterZerlauth/TwinCAT)
├─ roadmap.md              (this file — master plan)
├─ GO-PORT-ANALYSIS.md     (C++ analysis, all files)
├─ ads/                    (protocol package + roadmap.md)
├─ ams/                    (AMS UDP service package — planned 2026-12-29)
├─ logging/                (shared logger package — 2026-12-28)
├─ router/                 (router service + roadmap.md)
├─ client/                 (sync client + roadmap.md)
├─ server/                 (ADS server + roadmap.md)
├─ benchmark/              (Phase 4 — Go vs C++ AdsLib benchmark tests)
├─ cmd/
│  ├─ adsrouter/main.go
│  ├─ adsserver/main.go
│  ├─ adsclient/main.go
│  └─ adstool/main.go      (adstool CLI — planned 2026-12-29)
└─ third_party/ADS/       (C++ reference clone, not built)
```

## Code-structure refactor (move-to-ads) — HIGH priority (2026-12-26)

Audit of wire codecs living outside the shared `ads/` package. Most parallel
client/server structures ALREADY share codecs via `ads/` (basic
Read/Write/ReadWrite/WriteControl, DevNotePush, RpcEncodeParam/DecodeParam,
StartProcess, DeviceInfo, AddDevNote/DelDevNote, FileFindData). Remaining gaps
+ oversized files. User chose the FULL refactor ("c"). Execute serially
(no-parallel rule); commit+gate each phase.

- **Phase 1 — DONE (a489a15):** shared 0xF00E RPC declaration codec. New
  `ads/rpcinfo.go` (RpcParamInfo / RpcMethodInfo / EncodeRpcMethodInfo /
  ParseRpcMethodInfo) + `ads/rpcinfo_test.go`. `client/rpc.go`
  parseRpcMethodInfo and `server/rpc.go` rpcMethodInfo now use it — the
  duplicated hand-rolled codec is removed. `ads/rpc.go` RpcEncodeParam/RpcDecodeParam
  (param VALUE codecs) untouched. Client keeps rpcMethodInfo/rpcParamInfo cache
  types (Option A); rpcMethod/rpcParam/rpcKey stay server-side.
- **Phase 2 — DONE (381f553):** split `server/handler.go` (597→425 lines).
  Dispatch core stayed in handler.go; the contiguous helper block moved into
  handler_parse.go / handler_payload.go / handler_symbol.go (imports fixed per
  file; `bytes`+`errors` dropped from handler.go). Default + cxx gates green.
  Original plan kept below for reference:
  KEEP the dispatch
  core (HandleFrame / dispatch / responseHeader / handleRead / read /
  handleWrite / write / handleReadState / handleWriteControl / handleReadWrite /
  readWrite / clampRead). MOVE the contiguous helper block (line numbers as of
  a489a15) into three NEW files:
  - `handler_parse.go` (:422-497): parseReadRequest, parseWriteRequest,
    parseReadWriteRequest, parseWriteControlRequest (parse into ads/ types).
  - `handler_payload.go` (:498-536): resultPayload, readDataPayload,
    readErrorPayload, errorCode.
  - `handler_symbol.go` (:537-591): symbolName, splitWriteByName, hookReadName,
    hookReadWriteName.
  Move each function's doc comment WITH it (docs sit ~2 lines above the def —
  do NOT blind-sed; read the ranges). After moving, fix per-file imports (Go
  errors on unused; handler.go may drop encoding/binary etc.). NOTE: an
  index-group split is NOT clean (groups are inline switch cases calling other
  methods) — responsibility split chosen instead. Re-grep handler.go for current
  line numbers before moving.
- **Phase 3 — DONE (19f877c):** file-service codecs moved into `ads/`. Recon
  showed FOpen/FRead/FWrite/FDelete already share ads.ReadWriteRequest; the
  real gaps were the TcFileFindData encoder and the FRENAME NUL pair. Added
  `ads.EncodeFileFindData` (pairs with ParseFileFindData), `ads.EncodeNulPair`
  + `ads.SplitNulPair`, and `ads/adsfile_test.go`. `server/adsfile.go`
  (fileFindDataImage, splitNulPair), `client/adsfile.go` (RenameFile) and its
  test now use the shared codecs.
- **Phase 4 — DONE (c42452d):** split `server/adsfile.go` (503 lines)
  into `adsfile.go` (service handlers: fileService dispatch + F* ops +
  splitNulPair + fileErr) and `adsfile_store.go` (FileStore backing store:
  jail resolve, symlink checks, handle/cursor tables, findStat/findChildren,
  fileAttrs, fileFindDataImage). Pure structural move; all gates + cxx
  file-service integration tests green.

Constraints: comments ≤2 lines / ~50 chars (binding); serial only (no
subagents); gates each phase — `gofmt -l .`, `go vet ./...`,
`go test -race -count=1 ./...` (+ `go test -tags cxx -race -count=1
./integration/...` when server changes); commit EXPLICIT paths; do NOT overwrite
`ads/rpc.go`. Do NOT modify any .cpp/.h (user rule).

## File-split plan (oversized files) — COMPLETE (2026-12-27)

Thresholds recorded in AGENTS.md (local, gitignored): ~400 lines production,
~600 tests; max 3 nested functions (closures) per function. Nested-function
audit: no violations (ads/rpcinfo.go <=2, benchmark/sweep.go <=1 per func).
User said "all" — executing every split serially, one per phase.

### Progress
- **ads/symbol.go — DONE (80a49da):** EncodeValue/DecodeValue -> `symbol_value.go`.
- **ads/errors.go — DONE (4e03212):** code tables + codeName -> `errors_tables.go`.
- **benchmark/sweep.go — DONE (bca8064):** orchestration (runGoSweep/result/sweepSetup/Options/windows) kept; workers+measurement -> `sweep_ops.go`; CSV/percentile/naming/makePayload -> `sweep_report.go`.
- **server/handler.go — DONE (279387a):** dispatch core (arenaPool/HandleFrame/dispatch/responseHeader) kept; read/write ops + clampRead -> `handler_ops.go`.
- **router/dispatch_test.go — DONE (1af4ba9):** dispatch core + lifecycle + handleFrame kept; 6 TestDeliver* -> `dispatch_deliver_test.go`.
- **server/handler_test.go — DONE (249a580):** core/control + helpers kept; read/write ops -> `handler_ops_test.go`; symbol download/bigtype -> `handler_symbol_test.go`.
- **integration/client/client_test.go — DONE (2673504):** core + shared helpers/consts kept; symbol tests -> `client_symbols_test.go`; notification tests -> `client_notify_test.go`.
- **client/api_test.go — DONE (9cf2eda):** fake/dial/connect kept; -> `api_device_test.go`, `api_symbol_test.go`, `api_rw_test.go`, `api_error_test.go`.
- client/notify_test.go (610) — intentionally skipped: cohesive notification suite, barely over threshold (user decision).

### Production (>400) — proposed splits
- **ads/symbol.go (415)** -> `symbol.go` (SymbolEntry type, ParseSymbolEntries/
  parseSymbolEntry, EncodeSymbolEntry/EncodeSymbolEntries, DataTypeName, consts)
  + `symbol_value.go` (EncodeValue ~165L, DecodeValue ~75L). Value codec split
  from entry framing; shared consts stay in symbol.go (same package).
- **ads/errors.go (498)** -> `errors.go` (Error type, Error/Is/Check) +
  `errors_tables.go` (6 code-table var blocks + codeName). codeName is a
  ~286-line lookup (:205-490) — consider converting to a map table while moving
  (behavior-preserving).
- **benchmark/sweep.go (520)** -> `sweep.go` (runGoSweep, result, sweepSetup/
  Options, windows) + `sweep_ops.go` (goWorker, goPushWorker, opFactory,
  goOpFactory, dialBenchClient, newGoWorker, measureGoOps, measureGoPush) +
  `sweep_report.go` (csvFields, percentile, benchNamesForSize, makePayload).
- **server/handler.go (425)** — borderline (split in move-to-ads Phase 2).
  Optional: `handler.go` (HandleFrame/dispatch/responseHeader/clampRead) +
  `handler_ops.go` (handleRead/read/handleReadState/handleWrite/write/
  handleWriteControl/handleReadWrite/readWrite).

### Tests (>600) — proposed splits (mechanical)
- **client/api_test.go (1838)** -> by API area (api_read_test.go, api_write_test.go,
  api_notify_test.go, api_rpc_test.go, api_file_test.go, api_state_test.go, ...).
- **integration/client/client_test.go (1114)** -> by feature.
- **server/handler_test.go (1016)** -> by index group (symbol/rpc/file/
  notification/process).
- **router/dispatch_test.go (864)** -> by route scenario.
- **client/notify_test.go (610)** — borderline.

### Under threshold (no action)
client/client.go 384, router/router.go 359, server/symboltable.go 355,
ads/payload.go 351, server/adsfile_test.go 577, server/symboltable_test.go 520.

### Execution notes (when given go-ahead)
Same approach as the move-to-ads refactor: move each function's doc comment with
it; fix per-file imports (Go errors on unused); gofmt -w; gates `gofmt -l .`,
`go vet ./...`, `go test -race -count=1 ./...` (+ `go test -tags cxx -race
-count=1 ./integration/...` when server changes); commit EXPLICIT paths; push;
mark DONE here. Production splits preserve behavior; test splits are mechanical.
Honor the max-3-closures rule (extract flat helpers). Serial only (no subagents).
Do NOT modify .cpp/.h/third_party.

## Allocator rework — arena removed (2026-12-27)

Replaced the server's pooled arena allocator with the standard Go allocator.
- Removed `server/internal_zalloc` (Zig-style arena + `sync.Pool` `arenaPool`)
  and the per-`Serve` local arena; handlers now allocate through a
  per-instance `allocator.Allocator` (`allocator.NewAllocator()`) owned by each
  `Server` — no package-level singleton.
- `allocator/` was a pre-existing separate `module zalloc` (an unused duplicate
  of `internal_zalloc`); as a module boundary it could not be imported as
  `.../TwinCAT/allocator`, so its `go.mod` + duplicate files were removed and it
  is now the real `package allocator`. Old files remain in git history (be651d1).
- Benchmark-validated (benchstat, n=6): no regression — server `HandleFrame`
  ~4% faster, handler micro-benchmarks 12-31% faster. Only cost: +1 alloc/op on
  the `Serve` path (payload now `make()`d instead of arena'd), no speed change.
- Why: the arena forced a `make(out)` copy on `HandleFrame` plus pool overhead;
  `make`+GC for small short-lived payloads is leaner and faster.
- Follow-up (2026-12-28): the `allocator.Allocator` seam turned out to be an
  empty struct whose only method was `make([]byte, n)` — no pooling was ever
  added on top — so the package was deleted and handlers call `make` directly.
  Pure simplification: no wire/behavior/perf change; full gates green
  (race suite, staticcheck, 55/0/0 cxx harness).

## macOS support — investigation (2026-12-27)

**Status: APPROVED 2026-12-27 — user: "mac support is also a goal".
Work the four items below. Go side is ready today; the C++ harness
scripts need one small fix.**

The project runs on Windows/Linux. Investigation 2026-12-27:

- **Go library: fully portable — verified.** `GOOS=darwin GOARCH=arm64`
  and `amd64` cross-compile clean (`CGO_ENABLED=0 go build ./...`; no cgo
  anywhere, stdlib only). Only platform touches in the tree: `syscall.SIGTERM`
  in the two `cmd/` mains (works on darwin) and the `runtime.GOOS == "windows"`
  skip in `server/startprocess_test.go` (its `/bin/sh`-based spawn test runs
  unchanged on macOS). Process spawning uses portable `os/exec`.
- **C++ harnesses: portable with script fixes.** The vendored AdsLib maps
  Winsock→POSIX on non-Windows (`third_party/ADS/AdsLib/wrap_socket.h`:
  `arpa/inet.h`/`sys/socket.h`/errno shims), so it builds on macOS with
  clang + cmake (+ OpenSSL via brew for the TLS variant). Blockers are
  script-level only: `integration/{router,server}/cxx/build.sh` use `nproc`
  (absent on macOS → `sysctl -n hw.ncpu` or `getconf _NPROCESSORS_ONLN`);
  `g++` resolves to clang++ with Xcode CLT. `mock_server.cpp` is plain
  C++14 `-pthread` — fine as-is.
- **CI:** add `macos-latest` to the ci.yml Go-test matrix (trivial; the
  24h rate-limit gate runs on ubuntu and its GNU-`date` usage is unaffected).
  Optionally a macOS `cxx` job after the `nproc` fix.
- **Release:** release.yml builds linux/amd64, linux/arm64, windows/amd64 —
  add `darwin/arm64` (+ `darwin/amd64` if Intel Macs matter) to the build and
  package loops; cross-compiles from the ubuntu runner, no new runner needed.
- **realtc suite** stays Windows-only (real TwinCAT is Windows).

Items (if greenlit):

1. [x] `nproc` fallback in `integration/{router,server}/cxx/build.sh`.
2. [x] `macos-latest` in the CI Go-test matrix; suite green there.
3. [x] darwin targets in release.yml build/package loops.
4. [ ] (optional) macOS cxx job in CI.

## RPC parameter ergonomics — JSON vs typed alternatives (2026-12-27)

**Status: DECIDED 2026-12-27 — option 1 (struct-based typed API).
User: "i want option 1, if it works, i dont need the old style api" —
so `InvokeRpcMethod(...any)` gets replaced, not kept alongside.**

`client.InvokeRpcMethod(path, method, in ...any) (any, []any, error)` works,
but every call site pays for the `any`: arguments must be passed as the exact
codec Go types (int32 for DINT, float32 for REAL, …) and results come back
as `any` needing type assertions; OUT parameters are index+assert. User
question: take JSON in/out to be generic? Is there a better solution?

### Wire reality (investigated 2026-12-27)

- RPC parameters are **binary PLC types**: 0xF012 declares `{DataType, Size}`
  per parameter — **no names** (`ads/rpcinfo.go`) — and 0xF011 carries raw
  bytes. `ads.RpcEncodeParam` maps scalars → fixed-width ints/floats,
  STRING/WSTRING → sized char buffers, BIGTYPE → **opaque raw bytes** (structs
  and arrays carry no field schema on the wire).
- JSON is therefore only self-describing for scalars + STRING. The 0xF012
  declaration disambiguates JSON numbers per parameter (DINT vs LINT vs REAL),
  so a JSON facade is *feasible* for scalar/STRING methods — but BIGTYPE stays
  opaque (no schema to map into/out of), and positional mapping is the only
  option since the wire carries no parameter names.
- Conclusion: JSON cannot replace the binary wire generically. It can only be
  a **convention layered on top** — a method declared with a STRING parameter
  carrying JSON text, parsed PLC-side. That works against real TwinCAT too,
  but it is a server/application design pattern, not a client library feature.

### Options

1. **Struct-based typed API (recommended candidate).** Mirror the server-side
   `RegisterRpc2` ergonomics on the client: define in/out Go structs, the
   client reflects over them and converts per the 0xF012 declaration —
   e.g. `InvokeRpcStruct(path, method, in any, outPtr any) error`. Positional
   struct fields map 1:1 to declaration order (names don't exist on the wire).
   Compile-checked shapes, no assertions at call sites, no wire change. Cost:
   a reflection/conversion layer (roughly rpc2.go-sized) covering scalars,
   char arrays and BIGTYPE round-trips.
2. **Generics sugar (lightweight).** Go 1.27 is available. E.g.
   `InvokeRpc[R any](c, path, method, in ...any) (R, []any, error)` — typed
   return without assertions; inputs stay `any`. Cheap, but half a solution.
3. **JSON facade.** `InvokeRpcJSON(path, method, in any) (any, error)`
   converting through the declared types where they map (scalars/STRING).
   Feasible but: BIGTYPE unsupported, a third API surface alongside
   `InvokeRpcMethod` and option 1, and its conversion layer costs about as
   much as option 1 with less coverage.
4. **App-level JSON convention (no library change).** Document the
   STRING-carries-JSON pattern for methods that want it (PLC-side ST parses
   it).

Recommendation: option 1 as the ergonomic fix (option 2 as a cheap add-on);
keep JSON as an app-level convention (option 4), not a wire-level feature.
**Decision: option 1, replacing `InvokeRpcMethod`.**

## Decisions recorded (2026-12-27)

User decisions after the open-points review:

1. **RPC ergonomics:** option 1 — struct-based typed API mirroring the
   server-side `RegisterRpc2` reflection. The old `InvokeRpcMethod(...any)`
   API is removed once the struct API works ("i dont need the old style api").
2. **Client API cleanup:** approved in full — make `LocalAddr()` private,
   drop/consolidate `Dial`/`DialTimeout`, extract `connection.go`.
3. **macOS support:** a goal — do the four items in the macOS section
   (nproc fallback, CI matrix, darwin release targets, optional cxx job).
4. **License:** GPL-3.0 ("so i can keep the control about comercial use").
   The vendored `third_party/ADS/` stays MIT (Beckhoff) — MIT→GPL-3.0 is a
   one-way compatible combination; the vendored tree keeps its own notice.
5. **Real-TwinCAT re-verify:** user already tests against a real PLC on
   Windows ("so far it was good"); the final `go test -tags realtc` run is
   user-managed, not scheduled here.
6. **First release:** all release prerequisites tracked in the checklist
   below.

## Test reorg — black-box `<pkg>/test/` packages (2026-12-27)

Mirrors the `client/test/` split (commit `739b27f`): black-box tests move
to `<pkg>/test/` as `package <pkg>_test`, white-box tests stay in-package,
shared helpers are duplicated. `router/` stays as-is (all 10 files are
white-box). Scope approved by user 2026-12-27.

- **ads:** 19 of 21 test files moved to `ads/test/` (`package ads_test`).
  `errors_test.go` + `nulstring_test.go` stay internal (they touch
  `codeName`, `nulTrimmed`, `parseNulString`).
- **server:** 8 test files moved to `server/test/` (`package server_test`):
  array, benchmark, handler, handler_ops, handler_symbol, lifecycle,
  struct, symboltable. `register_test.go` was moved then reverted — it
  asserts on the unexported `s.netId` field, so it stays internal. Nine
  files stay white-box: adsfile, hooks, notification, register, rpc,
  rpc2, server, startprocess, sysserv.
- **New helper files:** `server/test/rpc_helpers_test.go` (copies of
  `rpcResult`/`rpcRespData` for the moved array/struct tests) and
  `server/helpers_test.go` (copies of `testServer`, `call`, `readPayload`,
  `rwPayload`, `reqHeader`, `u16At`, `u32At` for the staying white-box
  files, after `handler_test.go` moved out).
- **Method:** `git mv` + package rename + identifier prefixing via
  exported-name list (AST-extracted; `gofmt -r` cannot rewrite type
  positions), struct-literal keys and `.`-prefixed selectors skipped.
  Compiler-driven fixes only where needed.
- **Parity:** all 227 Test/Benchmark function names preserved
  (verified by name-set diff before/after). Gates green: gofmt, vet,
  `go test -race ./...`, staticcheck, C++ harness
  (`-tags cxx -race`, 55 PASS / 0 SKIP / 0 FAIL).

## Coverage-gap tests — zero-cov functions (2026-12-27)

After the reorg, a merged `-coverpkg` analysis (deduped by block key,
max count) found 14 library functions with zero coverage (`cmd/` and
`benchmark/` glue excluded by design). All are now covered with no
production changes; total statement coverage 79.7% → 81.3%.

- **router:** `Name`/`ListenAddr`/`TlsListenAddr` getters, `netIdFromIPv4`
  (pure), `deriveNetId` (host interface; skips without non-loopback IPv4),
  `dropPendingKey`, `Run` (bind+stop and the already-serving→`Wait` path),
  `Wait` (before Start / after Stop), `LoadCACert`/`LoadKeyPair` (in-test
  generated certs; success + all error paths). New files
  `lifecycle_test.go`, `netid_test.go`, `dispatch_pending_test.go`,
  `tls_load_test.go`; `TestTlsListenAddr` appended to `config_test.go`.
- **server:** `defaultRouterAddr` (internal test, `defaultaddr_test.go`),
  `AddSymbolWithTypeName` (Server wrapper; `server/test/symboltable_test.go`),
  `Start` (default port 48898 with an in-process router, skip-guarded when
  the port is occupied; `server/test/lifecycle_test.go`).
- **client:** `rpcDecodeBytesField` via BIGTYPE IN/OUT (`[]byte` and
  `[N]byte` forms), plus the short/truncated OUT-segment and OUT-count
  mismatch branches of `parseRpcSegments`
  (`client/test/rpc_test.go`).
- Gates green: gofmt, vet, `go test -race ./...`, staticcheck, C++ harness
  (`-tags cxx`, 0 SKIP / 0 FAIL).

## Benchmark analysis — full run 2026-12-27 (evening)

Full Go-vs-AdsLib sweep (`./benchmark/run.sh`, 276 rows, zero errors),
snapshot `results/2026-12-27b.csv`; development graph in
`results/development.svg` (ops/sec per run, log scale + parity geomean).

- **Parity trend:** geomean go/cxx ops ratio 0.893 (12-23) → 0.921
  (12-24) → 0.881 (12-27a) → 0.879 (12-27b). No sustained improvement;
  small cells swing ±20% run-to-run (1 s windows are noisy).
- **Worst cells — small-payload latency at conc=1:** go runs 0.68–0.73×
  of C++ (rw_hnd@1B 0.68, syminfo 0.70, dtypes 0.71, read/write_name
  ≤1KiB ~0.72–0.73). Both clients share the same router+server fixture,
  so the gap is purely client-side per-request overhead: two
  `SetWriteDeadline` calls + one `time.NewTimer` per request, ~2.3 KiB
  of frame allocation per round trip (micro: encode 1152 B/1 alloc,
  decode 1112 B/4 allocs), plus reader-goroutine wakeup for responses.
- **Go wins — bulk payload:** read_name@1MiB@1 1.12×, rw_hnd@64KiB@1
  1.12×, write_hnd@64KiB@1 1.06×, read_name@64B@64 1.04× (the fused
  write path + read pipeline pay off once the payload dominates).
- **Worst tails — 1MiB at conc 16/64:** go p99 14.7–97.5 ms vs C++
  13.2–53.9 ms; at 1MiB@64 go also loses throughput (write_name 1741
  vs 2260 ops/s). 64 workers × 1 MiB = 64 MiB in flight: socket-buffer
  and GC pressure show up as tail variance, not steady-state cost.
- **Micro hotspots:** `BenchmarkSymbolUploadBlob` 66 µs/op with 1014
  allocs/op (253 KiB/op) — per-entry allocation in the upload blob;
  `BenchmarkRouterDispatchRead` 51 µs/op matches the sweep's
  small-read latency, consistent with the parity gap above.
- **Harness finding — `control` command drift:** the Go sweep dropped
  `control` in `ecae0ae` (with `client.SetState`), but the C++ harness
  still measures it and the driver merges C++ rows unfiltered — tonight's
  CSV carries 4 orphan `cxx,control` rows. Fix options: filter C++ rows
  to the Go command set, or re-add `control` to the Go sweep via
  `ReadState`+`WriteControl`.
- Candidate follow-ups: trim the small-request path
  (deadline/timer/allocation budget), profile `SymbolUploadBlob`,
  resolve the `control` drift — all three implemented 2026-12-28 (next
  section); longer windows for regression detection still open.

## Performance work + full run 2026-12-28 — done (2026-12-28)

The 12-27 evening follow-ups were implemented, plus a server write-path
rework; the full sweep re-run the same day flipped parity from 0.88 to
**1.27 geomean**. Numbers and method: `benchmark/README.md` § Results;
snapshot `results/2026-12-28.csv`; trend `results/development.svg`.

### Hot-path optimizations (committed 2026-12-27/28)

- **client `813c080`** — reuse the response timer + buffer frame reads on
  the request path (the 12-27 small-payload budget: two deadline calls +
  one timer + ~2.3 KiB per round trip).
- **server `57aa977`** — buffer frame reads in `Serve`.
- **ads/server `2adb7ba`** — encode symbol entries without per-entry
  allocation (the `BenchmarkSymbolUploadBlob` hotspot: 1014 allocs/op,
  253 KiB/op).
- **server `acb8d39`** — copy-on-write values + no-copy read views:
  writes publish fresh value arrays; reads hand out live slice headers
  under the lock and read the immutable array lock-free (public
  `Get`/`GetByHandle` still deep-copy). 1 MiB read path ~309→121 µs,
  3→1 allocs/op.
- **server `0bdb5af`** — drop the redundant value clone in the
  write/read handlers: by-name writes skip the `Get` deep clone (the
  name is already in hand); handle writes resolve the name via
  `nameByHandle` without copying the value. The old path cloned the
  whole value under the global table lock twice per write.
- **server `e2cad61`** — copy large values (≥512 B) outside the table
  lock: validate under the lock → copy the request-local value outside →
  revalidate + publish under a second hold (revalidation matters: symbol
  download 0xF00C can resize/lock a symbol between the phases). Small
  values keep the single hold. Motivated by the concurrent-write probe
  (`benchmark/concurrent_test.go`, `83dcf35`): 2 writers reached only
  0.45–0.60× single-writer throughput, 8 writers 0.09–0.15×.
- **server `7bfa9c5`** — fuse handle writes (resolve+publish in one lock
  hold below the COW threshold; large-value writes 3→2 holds) and skip
  the ONCHA notification scan entirely when the atomic watcher count is
  zero (no mutex, no map scan per write).

### Harness alignment

- **`071a7c1`** — drop `control` from the C++ command set (resolves the
  12-27 "control drift" finding; both clients cover the same 14
  commands; `latest.csv` filtered).
- **`83dcf35`** — concurrent write scaling probe (N goroutines, one
  symbol table, per-writer counters; evidence for the COW work above).

### Full run 2026-12-28 (sweep F)

272 rows (136 cells × 2 clients), zero errors. **Parity geomean 1.27**
(was 0.88 on 12-27): small payloads 1 B–1 KiB ~1.5×, large writes /
read-writes remain the gap (~0.86× geomean; worst cells 0.65–0.69×:
`write_name` 1 MiB c4, `rw_hnd` 64 KiB c1); `notify_push` geomean 0.98.
Cap-controlled A/B probes attribute +41–67% (64 B) and +5–21% (1 KiB)
of the write-cell lift to the server work above. **Environment caveat:**
first run under the 4-core thermal cap (`GOMAXPROCS=4`) — the in-process
Go sweep's conc=64 cells run ~3× the pre-cap runs while the
GOMAXPROCS-immune C++ client stays flat; re-measure on a cool machine
before acting on the 1 MiB numbers. The re-measurement probe (same day,
snapshot `results/2026-12-28b.csv`) lands at geomean **1.40** and
confirms the large-payload gap is real but milder than the baseline:
all but one of the 24 large write/read-write cells sit at 0.64–0.94×
(the exception `write_name` 1 MiB c1 at 1.09×), while the baseline's
worst 0.65–0.69× do not reproduce exactly — these cells swing ±0.15
run-to-run. READMEs refreshed against this run (`5017b45`); the main
README later slimmed to an overview (`470e047`).

### Weak-cell pass: the `CmdReadWrite` double copy (2026-12-28)

Full performance-aware pass on the 0.64–0.94× large write/read-write
cells. Client per-op survey: `write_hnd`/`write_name` already single-copy
via `requestSplit(EncodeHeader(), data)`; the read paths send only tiny
request payloads and parse responses as subslices (no copy). One real
waste found: **`rw_hnd`** — `ReadWriteRequest.Encode()` copied the write
data into an intermediate payload buffer, which `requestSplit` then
copied again into the wire frame (~2× payload memory traffic per op;
C++ `AmsRequest` builds one payload-sized `Frame`). Fix: new
`ads.ReadWriteRequest.EncodeHeader` + `client.ReadWrite` routed through
`requestSplit` — wire-identical bytes, one copy. Measured in-process
(`BenchmarkRouterDispatchReadWriteLarge`, new, 64 KiB round trip, 5
samples each side): **803 KB → 729 KB per op, 20 → 19 allocs**, ns/op
~218 → ~200 µs avg (round-trip noise, trending down). All gates green
(race, staticcheck, cxx 55/0/0).

Stop verdict for the rest of the gap: the remaining per-op costs are the
frame `make` zero-init and syscalls, which C++ pays symmetrically on its
write path (per-request `Frame` construction). The one C++ advantage —
reused `readBuf` scratch on the read path — has no safe Go equivalent:
`ReadByHandle`/`ReadByName` return caller-owned slices, so an internal
reuse buffer would corrupt retained results without an API change
(e.g. read-into-buffer). Not worth it under the sweep's ±0.15 run-to-run
swing. Documented, not pursued.

## Code scanning — alert #1, disabled certificate check (resolved 2026-12-28)

GitHub code-scanning alert #1 (`go/disabled-certificate-check`, CWE-295,
security severity high) flagged `InsecureSkipVerify = true` in
`router/tls.go` `TLSPolicy` — two sites: SelfSigned mode and
SharedCA + `IgnoreCn`.

Investigation found a **real bug**, not just a scanner false-positive: the
SharedCA + `IgnoreCn` path set `InsecureSkipVerify = true`, which in Go
disables **both** chain and hostname verification. The roadmap's earlier
note that it "verifies the chain against `RootCAs`; only the hostname is
skipped" was wrong — the `IgnoreCn` path performed **no** certificate
verification at all (a MITM gap). `IgnoreCn` itself is spec-mandated
(`SECURE_ADS_SPEC.md` S3) and cannot be removed; Go has no way to skip
only the hostname check without `InsecureSkipVerify`.

Resolution (option 1 — enforce verification inside the TLS stack):

- **SelfSigned:** `InsecureSkipVerify` stays (a self-signed cert can't
  verify against a CA; only the fingerprint is known), but a custom
  `VerifyPeerCertificate` now pins the peer cert by SHA-256 fingerprint
  **during the handshake** (`verifyPeerFingerprint` in `router/tls.go`).
  The redundant post-handshake pin check in `route.go` `dialTLS` was
  removed; `dispatchRemote` maps dial failures to precise AMS codes
  (2026-12-29 — see the real-PLC section below).
- **SharedCA + `IgnoreCn`:** `InsecureSkipVerify` stays (to skip the
  hostname), but a custom `VerifyPeerCertificate` (`verifyPeerChain`)
  verifies the leaf chain against `RootCAs` (with intermediates), leaving
  `DNSName` unset so only the hostname check is skipped — matching
  TwinCAT `IgnoreCn` semantics and closing the MITM gap.
- SharedCA without `IgnoreCn` keeps Go's default verification (chain +
  hostname) unchanged.

Tests: `router/tls_verify_test.go` (`TestVerifyPeerChain`,
`TestVerifyPeerFingerprint`, `TestTLSPolicyVerifiers`) plus the existing
`TestSecureRouteWrongFingerprintRefused` / `TestSecureRouterRouteEndToEnd`
/ `TestSecureRouteCredentials` e2e tests, all green. The alert can now be
dismissed as resolved in the GitHub UI.

Status: resolved; fingerprint pin and CA-chain verification enforced
in-handshake and tested.

## Protocol logging — implemented (2026-12-28)

User request: an advanced protocol log across all three packages, **off by
default**, activated per package with `client.Logging(true)`,
`server.Logging(true)`, `router.Logging(true)`. Simple `fmt.Printf`-style
output, no extras; every line starts with `[functionName] ...`.
Debugging aid only (user, 2026-12-28): simple console logging, **no file
logging**.

Status (done 2026-12-28): `logging/` package + all three wirings landed
(`9bccfad` package; `2813e78` client; `1a33071` server; `a63bc4f` router).
Wired call sites (the core event boundaries):

- **client:** `Connect` (target bind), `portConnect` (router NetId +
  assigned port), `requestSplit` (request `->` and response `<-` frames:
  cmd/len/invokeId, then invokeId/flags/err/len), `Close`.
- **server:** `dispatch` (every inbound request frame: src/cmd/len) — the
  single point both `Serve` and `HandleFrame` route through.
- **router:** `dispatch` (every inbound request frame:
  target/cmd/len/invokeId) — the single entry point for local and remote
  routing.

Deliberately deferred: notification push logging (noisy at the 1 ms cycle
floor — resolves the open question below) and the wider coverage sketch
below (registration, symbol-table changes, TLS handshake, file/process
ops); add call sites there only if a debugging need arises. All gates
green after wiring: gofmt, vet, race suite, staticcheck, cxx harness
55/0/0 (logging off = zero behavior change).

Design sketch (exploration 2026-12-28; structure fixed by user decisions
2026-12-28 — shared logger *package* (code) in a root `logging/` folder,
but client/server/router each hold their OWN logger instance, never one
instance shared across all three; implemented 2026-12-28):

- **API:** package-level `Logging(enabled bool)` in each package, toggling
  a package-held `*logging.Logger` — each package creates its own instance,
  so the three switches stay independent (per-instance `atomic.Bool`,
  togglable at any time).
- **Output:** `fmt.Fprintf(os.Stderr, "[fn] ...\n", ...)` (keeps stdout
  clean for service use); `fn` = short function name via `runtime.Caller(1)`
  (strip module path and `(*Type).` receiver).
- **Zero cost when off — the refactor risk:** an unguarded variadic `logf`
  still boxes its args (heap allocs) when disabled, so every call site must
  be guarded `if log.Enabled() { log.Logf(...) }`. The hot paths — client
  `request`/`requestSplit` (`client/client.go`), server `HandleFrame`
  dispatch, router frame forwarding — must stay allocation-free while off.
- **Coverage (the "advanced" part), log at event boundaries, not per byte:**
  - client: dial/connect/close, router dial + port allocation, every
    request/response (cmd, iGrp, iOff, len, result), notification
    register/cancel/samples/drops, RPC, file ops, timeout + stale-response
    discards.
  - server: registration + state transitions (CONFIG→RUN, RECONFIG), every
    inbound frame in `HandleFrame`, symbol table changes, notification
    register/push, RPC invocation, file-service ops incl. jail rejections,
    process spawning.
  - router: listen/config at startup, connection open/close, port
    alloc/release (incl. client ports 30000–30127), frame forwarding with
    src/dst NetId+port and cmd, route add/del, TLS handshake, fingerprint
    check, TlsConnectInfo exchange.
- **Structure (user decision 2026-12-28 — one logger everywhere, superseding
  the per-package duplication sketch):** create a `logging/` folder in the
  repo root holding the single shared logger package:
  - `logging.New() *Logger` — client, server, and router each hold their own
    instance, so the three `Logging(bool)` switches stay independent.
  - `(*Logger).Logf(format, args...)` — `runtime.Caller(1)` extracts the
    calling function's name for the `[fn]` prefix; call sites use `Logf`
    directly (no wrapper functions — they would shadow the real function
    name).
  - `(*Logger).Enabled() bool` — the when-off guard.
  - A root-level (non-`internal/`) package is importable by module
    consumers, so the logger becomes public module API — accepted.
  - ~60–100 call sites across the three packages.
- **Implementation order:** (1) `logging/` folder + package + tests —
  DONE 2026-12-28 (`logging/logging.go`); (2) wire client — DONE
  (`2813e78`); (3) wire server — DONE (`1a33071`); (4) wire router — DONE
  (`a63bc4f`) — gates after each step.
- **Tests:** `logging/` package tests (prefix format, caller-name
  extraction, toggle, silence when off); per-package toggle test — swap
  `os.Stderr`, assert the `[fn]` prefix, assert silence when off;
  black-box in `client/test/` + `server/test/`, in-package for `router/`
  (router tests stay white-box).
- **Gates:** full suite + cxx harness (logging off = zero behavior change);
  quick benchmark A/B to confirm no off-path regression on the hot paths.
- **Open questions:** `-log` flag on the three `cmd/` binaries (without one
  the shipped binaries cannot be toggled without a code edit) — still open;
  stdout vs stderr — resolved: stderr (stdout stays clean for service use);
  log every notification push — resolved: skipped for now (noisy at the
  1 ms cycle floor).

## Read-into-buffer — the client decode target (2026-12-28)

The weak-cell pass's stop verdict ("read-into-buffer … documented, not
pursued") was revised after ceiling measurement: the per-response payload
decode is the last real C++ AdsLib advantage (the reused `readBuf`
scratch), and the mechanism is worth building — not because the sweep
would show it (the C++ harness is frozen and cannot call the new API;
the win sits inside the sweep's ±0.15 swing), but because it removes the
sustained GC pressure of one payload-sized allocation per large read.

### Ceiling measurement (probe, before building)

Isolated decode delta — fresh `make`+`ReadFull` vs reused-buffer
`ReadFull` (`BenchmarkPayloadReadFresh`/`Reused`, new): 64 KiB ≈ 10.5 µs
vs 0.55 µs, 1 MiB ≈ 238 µs vs 40 µs — about 10–15% of a large read round
trip (baselines: 64 KiB ≈ 103 µs / 369 KB per op; 1 MiB ≈ 1.29 ms /
5.28 MB per op), plus the GC churn of the per-read allocation.

### Mechanism (`client`, `ads`)

- `ads.ReadFrameHeader` splits framing (wire + AMS headers) from payload
  landing; `DecodeFrame` = header + make + ReadFull (behavior-identical).
  The client-internal `ads.Frame` type is retired (the client moved to
  `respFrame`).
- `roundTrip(cmd, pre, data, dst, pfxLen)` is the new frame core;
  `request`/`requestSplit` are thin wrappers — every caller keeps its
  `(ads.Header, []byte, error)` signature. `respFrame` carries the
  header, payload, and an 8-byte response prefix (result + read size) by
  value, so no buffer outlives the channel handoff.
- Decode target: `armDecode`/`disarmDecode` under a new `decodeMu`,
  armed before the write so the readLoop decodes the response straight
  into the caller's buffer. `recvResponse` gates on invokeId + payload
  fit and holds `decodeMu` across the in-target write; `disarmDecode`
  blocks until any in-progress write finishes, so a timed-out request's
  buffer is never written after the request returns. Non-matching frames
  fall back to a fresh buffer (the lock is not held across the
  fallback, so the next request's arm is never blocked).
- New public API: `ReadRawInto`, `ReadByHandleInto`, `ReadByNameInto` —
  bytes decoded, short reads and not-found invalidation mirroring the
  existing methods. Oversized/malformed responses miss the target and
  parse from a fresh buffer, no copy.

### Measured (after building)

`BenchmarkRouterDispatchReadInto` (new; full round trip, alloc vs into
on one shared fixture, 2 s windows): 64 KiB 103.9 → 98.3 µs/op and
369 → 295 KB/op; 1 MiB 1149.5 → 1071.0 µs/op and 5.28 → 4.23 MB/op —
about 5–7% time and ~20% bytes per op. Alloc count unchanged (18/op):
the remainder is fixed overhead plus the server-side response buffers,
which a client-side optimization cannot remove. The payload-sized
client allocation is gone — the B/op delta is exactly payload-sized.

Tests: 10 in-package cases (fast path, short/oversized responses,
not-found invalidation, zero-length, nil buffer, name/handle/raw forms,
push-interleaved race under `-race`) + API-surface cases in
`client/test/` (including the unconnected gate). All gates green:
gofmt, vet, race suite, staticcheck, cxx 55/0/0.

## ReadWriteInto and the 28g close-out (2026-12-28)

### The Into family completes

`client.ReadWriteInto` / `client.ReadWriteByHandleInto` (`be3bcab`) decode
the CmdReadWrite read-back straight into the caller buffer (read size =
`len(buf)`), completing the zero-alloc family. The benchmark `rw_hnd` op
switches to it (`70ddd43`), mirroring AdsLib's reused caller buffer on the
read-back leg. In-process A/B (`BenchmarkRouterDispatchReadWriteInto`, new;
3 s × 2 windows under the 4-core cap): 64 KiB 171.9 → 171.1 µs/op and
508 → 434 KB/op; 1 MiB 1640.6 → 1574.7 µs/op and 7.39 → 6.33 MB/op — the
saving is exactly one payload copy per op, as designed. The `ReadInto`
control re-run under the same conditions: −14%/−15% time with the same byte
delta.

At the sweep level the win does not show: 28g's rw_hnd group is −4% geomean
vs 28f, inside the ±15% run swing, and the C++ side dropped in step — the
large-payload absolute ceiling (~4–5 payload copies across client, router,
and server) is shared by both clients. Documented, not chased. 28g's worst
large cells: read_name 1 MiB at 0.76–0.80×.

### notify_push: documented, not a defect

The residual 0.97× push-rate gap was investigated to closure: ring-drop
policy and `stateMu` contention were ruled out by measurement; the residual
is delivery-path handoff under the 4-core cap (Go: readLoop → drop-oldest
channel → worker drain; C++ counts in the dispatcher-thread callback) plus
the server ticker's synchronous-write tick drops. Both clients are
server-limited at the ~1 ms/notification floor. Closed as environment-bound.

### 28g re-measurement and chart rework

28g: overall geomean 1.41× (136 cells), small 1.70×, large 0.96×, fixed
1.51–1.77×, push 0.97×; go÷cs 3.0–21×. The C# baseline is a separate
`-cs-only` re-run (the in-sweep pass failed transiently; one surviving
`write_hnd` 1 MiB cell carries 16 errors from the known registration drop
and is excluded from the ratio table).

The charts were reworked with this run: `parity.svg` derives its groups from
the data — all 14 commands with cells on both sides, restoring
`syminfo`/`list`/`dtypes`/`download`, which the generator's hardcoded
ten-group list had silently dropped (`control` stays out: cxx-only, no go
counterpart). `development.svg`'s throughput panels are now linear from 0
with 5000-step gridlines, and every value axis in all three charts starts at
0.0.

## realtc suite alignment to TC3 (2026-12-28)

The live-PLC suite (`integration/realtc/`) carried the same two protocol
mismatches plcclient hit on the real PLC, plus coverage gaps. Fixed after
the 53bdccb client work (TC3 RPC method calls + strings):

- **Atomic RW on 0xF005 removed:** TestReadWrite/TestReadWriteByHandle
  issued CmdReadWrite on 0xF005 with a symbol handle — TC3 answers
  0x0710 (verified on the live PLC; the AdsLib test never does it
  either). Replaced by TestAtomicReadWrite: the AdsLib
  testAdsReadWriteReqEx2 pattern — one atomic CmdReadWrite on 0xF003
  (NUL-terminated name → 4-byte handle), then release.
- **RPC test switched to the TC3 mechanism:** TestRpcMethod used
  InvokeRpc (0xF00D — ADSIGRP_SYM_DOWNLOAD2 on TC3; a Go-server-only
  convention). It now uses client.InvokeRpcMethod (method handle from
  "path#method" + CmdReadWrite on 0xF005) and reads back
  REALTC_RPC_COUNTER (MAIN.fbRpc.nCalls, DINT) to prove the method
  ran. New TestRpcMethodAdd covers a parameterised method:
  M_Add(20,22) must return 42 (REALTC_RPC_ADD).
- **STRING/WSTRING coverage:** TestStringIO/TestWStringIO round-trip
  MAIN.sText/MAIN.sWText via WriteAny/ReadAny (write-gated;
  REALTC_STRING/REALTC_WSTRING).
- **Docs:** client/README.md documents InvokeRpcMethod beside
  InvokeRpc; plcclient README refreshed (run.ps1 only — run.sh was
  deleted — fixed the realtc_test_symbols.st link, 13-point suite
  list); .gitignore comment fixed; the .st env-var mapping updated.

## PLC data type upload + RPC group move (2026-12-28)

Goal: `client.ListDataTypes()` — the C# `SymbolLoader.Datatypes`
equivalent (a real PLC shows 29 symbols / 65 data types, see
`cmd/plcclient/work.md`).

- **RPC index groups moved 0xF00D/0xF00E → 0xF011/0xF012.** Decoding
  TwinCAT.Ads 8.0.123 showed real firmware claims 0xF00D
  (SYM_DOWNLOAD2), 0xF00E (SYM_DT_UPLOAD) and 0xF00F (UPLOADINFO2)
  for its symbol/type system — this stack's custom RPC groups had to
  move off them (0xF011/0xF012 are free per AdsDef.h). Payloads
  unchanged; every Go reference uses the named constants, so the move
  propagated automatically (only comments/message strings needed a
  sweep). The C++ harness never used the old groups — cxx integration
  stayed green. Pre-1.0 breaking, sanctioned (VERSION 0.5.0-pre).
- **Upload info codec** (`ads/uploadinfo.go`): v1 (8 B, 0xF00C), v2
  (24 B), v3 (64 B, 0xF00F — symbol + data type counts, blob sizes,
  code page, flags). Server emits v3 with UTF-8 code page 65001 and
  the 64-bit-platform flag; base types are *not* in the blob (the C#
  client registers its built-ins when the flag is clear). A 0xF00F
  read shorter than 64 B is error 1797 (ErrInvalidSize), matching
  `AdsSymbolicServer`.
- **Data type blob** (`ads/datatype.go`): `DataTypeEntry` + strict
  parser/encoder for the 0xF00E wire format (verified against
  `AdsDataTypeEntry.Unmarshal`): 42-byte header, root strings are
  bytes+NUL with the u16 lengths in the header only (same convention
  as the 0xF00C symbol blob), array dims, recursive sub-entries, then
  flag-gated sections in C# order — GUID, copy mask, methods
  (skipped via the self-delimiting u32 walk), attributes (two u8
  lengths, then name/value), enums (u8-length names + Size-byte value
  images). Opaque trailing sections (refactor/deref/extFlags/
  softProtect) are tolerated — the entry chain advances by
  entryLength, which is what real PLCs require.
- **Server** (`server/typedefs.go`): `AddDataType` registry (deep
  copy, duplicate/empty-name rejection) + `TypesBlob` chunking that
  mirrors `TypeEntryMarshaler`: greedy pack, resume by entry index in
  the offset's low 31 bits (high bit = resume), and the C#
  42-byte minimum-lookahead stop.
- **Client** (`client/datatype.go`): `ListDataTypes()` — upload info
  via 0xF00F with 0xF00C fallback on any failure (C#
  ReadWithFallback), then the blob in 64 KiB chunks with a stall
  guard and a final count check. No handle/name caching (types have
  no handles); `ListSymbols` untouched (benchmark-sensitive).

## PLC symbol attributes (2026-12-28)

Goal: `symbol.Attributes` parity with the C# sample in
`cmd/plcclient/work.md` — real PLCs attach attributes to upload
entries (`const_runtime_replaced` on the `LREAL_CONST.*` constants,
`TcContextName: PlcTask` on `__PlcTask`).

- **Wire format** (verified against `AdsSymbolEntry.Marshal`/
  `Unmarshal` + `AdsAttributeEntry` in the TwinCAT.Ads 8.0.123
  decompile): after the three strings, flag-gated sections in C#
  order — 16-byte type GUID (0x8), attribute section (0x1000: u16
  count, then per attribute two u8 lengths + NUL name/value, values
  capped at 255), extended-flags u32 (0x8000); trailing refactor
  chain/padding tolerated, the chain advances by `entryLength`. The
  old C++ `AdsDef.h` predates the 0x1000/0x8000 bits (max bit 5 +
  `CONTEXTMASK 0xF00`); the Go constants are named from function
  (`SymFlagAttributes`, `SymFlagExtendedFlags`).
- **Parser** (`ads/symbol.go`): `parseSymbolEntry` used to jump
  straight to `EntryLength`, silently dropping attributes (and GUID /
  ext-flags). It now walks the sections — GUID and ext-flags are
  skipped (not modelled) so the attribute section stays findable;
  truncated sections are errors, trailing bytes are ignored (C#
  stores them as `_reserved`). `SymbolEntry.Attributes` reuses
  `DataTypeAttribute` — identical wire shape; `parseDTAttributes` is
  now shared (its vestigial `*DataTypeEntry` param dropped).
- **Encoder**: `SymbolEntrySize`/`AppendSymbolEntry` reserve and write
  the attribute section in place and set `SymFlagAttributes`
  automatically when attributes are present (C# does the same).
- **Server** (`server/symboltable.go`): `Symbol.Attributes` (deep
  copy in `clone`), `SymbolTable.SetAttributes(name, attrs)` (empty
  clears; >255-byte name/value → `ErrDeviceInvalidParam`; unknown
  symbol → `ErrSymbolNotFound`), `entry()` serves them in the 0xF00C
  blob, `Download` carries them through (update-in-place replaces).
- **Client**: `ListSymbols`/`ReadSymbol` surface the attributes (the
  name cache keeps them); no API change beyond the new struct field.
- **Tests**: codec golden + round-trip + GUID/ext-flags ordering +
  corruption/truncation cases (`ads/test/symbol_test.go`), server
  storage/clone/clear/error/download coverage
  (`server/test/symboltable_test.go`), client listing + cache
  (`client/test/api_symbol_test.go`). plcsim grew sample attributes
  (`OPC.UA.DA: 1`, `TcContextName: PlcTask`, empty
  `const_runtime_replaced`); plcclient section 3 prints an Attributes
  column — end-to-end 68 PASS / 0 FAIL against plcsim.

## SUMUP batch access — planned (2026-12-28)

Goal: read/write **many symbols in one ADS round-trip** via the SUMUP
index groups — the Go counterpart of the C# `TwinCAT.Ads.SumCommand`
batch API. Raised after the symbol-attribute work; **not scheduled**, a
candidate for a dedicated batch-access milestone.

- **State today**: the index-group constants are already stubbed in
  `ads/cmd.go` (`IGrpSumupRead` 0xF080, `IGrpSumupWrite` 0xF081,
  `IGrpSumupReadWrite` 0xF082, `IGrpSumupReadEx2` 0xF084) but
  **unreferenced** — no client or server logic uses them. The stubs
  omit `ReadEx` 0xF083, `AddDevNote` 0xF085 and `DelDevNote` 0xF086.
- **References**: the vendored C++ `AdsDef.h` defines all seven groups
  (0xF080–0xF086) but AdsLib never wraps them (header constants only).
  C# `TwinCAT.Ads` wraps them heavily (`TwinCAT.Ads.SumCommand`,
  ~8900 lines): `SumRead`/`SumWrite`/`SumReadWrite`/`SumReadEx`/
  `SumReadEx2`, batch `SumCreateHandles`/`SumReleaseHandles`, batch
  notifications, `SumCoERead`/`SumCoEWrite`. Wire: a list of entries,
  each `{IGrp, IOffs, Length}` (or a handle / instance path); the
  response is one u32 result code per entry, then one data block per
  entry. C# falls back to running each entry as a discrete command when
  the device lacks SUMUP.
- **Structs are NOT SUMUP symbols** (investigated 2026-12-28): SUMUP
  entries address `(IGrp, IOffs)` pairs or handles; a struct is one
  BIGTYPE symbol — a single memory image with no individually
  addressable fields — so SUMUP cannot decompose it. Structs stay blob
  reads with size-based packed/aligned layout detection (fix
  `d09613d`); the 0xF00E type upload carries exact field offsets
  (`DataTypeEntry.Offset` / `SubEntries`) if field-precise decode is
  ever needed.
- **Real value**: multi-symbol batching in one round-trip — e.g. read
  `MAIN.byByte` + `MAIN.byWord` + `MAIN.rReal` together, or batch
  create-handles-then-read. That is the genuine gap SUMUP fills.
- **Planned surface** (client): `SumUpRead` / `SumUpWrite` /
  `SumUpReadWrite` (+ `SumUpReadEx2`) over a list of `{Group, Offset,
  …}` or name-based entries, returning per-entry results so one failed
  entry does not fail the batch. Server-side SUMUP handling (answering
  SUMUP requests) is a separate, optional piece.
- **Probe before building**: C#'s fallback mode implies some devices
  lack SUMUP — probe TC3 3.1.2144 via the realtc suite first, then pin
  the wire format against the decompiled `SumRead`/`SumWrite`.

## `ams/` library + `adstool` CLI — planned (2026-12-29)

> **Status 2026-12-29: on hold — do not implement without a new
> go-ahead.** User decision: build and use the vendored C++ `adstool`
> instead (`tools/build-adstool.sh` → `build/adstool/adstool`, covered
> by the cxx-gated tests in `integration/adstool/`). The plan below
> stays as the reference design for a possible future Go port.

Goal: a Go equivalent of the C++ `adstool` CLI (reference:
`third_party/ADS/AdsTool/main.cpp`, 1144 lines) for talking to real PLCs
and routers — discovery, AMS route management, symbol read/write, raw
index-group access, file service, process start, state. Raised while
diagnosing the real-PLC connectivity block (missing AMS route on
192.168.0.8 for the workstation): `addroute` is exactly the operation
that unblocks it, and it does not exist in Go yet.

**User decisions 2026-12-29: (1) build a reusable library FIRST, then
the CLI on top of it; (2) the library folder is named `ams/`.** The AMS
UDP service code (port 48899) exists today only inside
`cmd/plcprober/discover.go` — `package main`, not importable.
Extracting it into `ams/` first means plcprober, adstool, and any future
tool share one implementation instead of copy-paste.

The protocol (reference `AdsLib.cpp` `SendRecv`, ~lines 40–254):
connectionless UDP to port 48899; 12-byte header (cookie `0x71146603`,
invokeId 0, serviceId), then a 24-byte fixed frame (zero AmsAddr +
tagCount) and a tag list (`u16 tag, u16 len, value`). Responses OR
serviceId with `0x80000000`. Service IDs: SERVERINFO 1, ADDROUTE 6.
Tags: PASSWORD 2, COMPUTERNAME 5, NETID 7, ROUTENAME 12, USERNAME 13,
FINGERPRINT 18.

### Phase 1 — reusable library: `ams/` package (steps 1–9)

1. **Scaffold `ams/`** — top-level package next to `ads/`, `client/`,
   `server/`, `router/`, `logging/` (same module — no separate go.mod).
   It is a peer protocol (the UDP service on :48899), not part of the
   TCP AMS tunnel in `ads/`. Stdlib only (`net`, `encoding/binary`,
   `time`, `errors`), no CGO, per ground rules.
2. **Wire-format core (`ams/frame.go`)** — constants (cookie, service
   IDs, tag IDs, port 48899), request builder (header + fixed frame +
   tag list), response validator (cookie, invokeId,
   serviceId|0x80000000), tag encode/decode helpers. One place for the
   byte layout; pin it with golden-frame tests against `AdsLib.cpp`.
3. **`Discover(targets []string, wait time.Duration) ([]System, error)`**
   — SERVERINFO query. Move the working code from
   `cmd/plcprober/discover.go`: request build, response parse,
   broadcast-target computation (incl. per-interface directed
   broadcasts), dedup by NetId+source. `System{NetId, AMSPort,
   ComputerName, RouteName, Source}`.
4. **`RemoteNetId(remote string) (ads.NetId, error)`** — the
   `GetRemoteAddress` equivalent: SERVERINFO query to `host:48899`,
   return the responder's AMS NetId (named `RemoteNetId` to avoid
   confusion with the `ads.NetId` type). This is what makes
   `adstool 192.168.0.33 ...` (plain-IP target) resolvable without
   knowing the NetId up front.
5. **`Fingerprint(remote string) (string, error)`** — the
   `GetRemoteFingerprint` equivalent (FINGERPRINT tag 18 in the
   SERVERINFO response); feeds the TLS fingerprint trust option.
6. **`AddRoute(remote, addr, netId, password, username, routeName
   string) error`** — ADDROUTE service (6), per `AdsLib.cpp
   AddRemoteRoute`: tags COMPUTERNAME (5), PASSWORD (2), USERNAME (13,
   C++ default `Administrator`), NETID (7), ROUTENAME (12). Sent TO the
   target router, which authorises the new route. **This is the
   unblocker for the real-PLC route problem** (once one machine can
   reach the PLC router, routes for other workstations can be added
   remotely).
7. **Unit tests (`ams/` + fake UDP server)** — a fake AMS UDP responder
   (pattern from `cmd/plcprober/discover_test.go`): happy paths for
   SERVERINFO/ADDROUTE, malformed frames, wrong cookie/serviceId,
   timeout behaviour.
8. **Refactor `cmd/plcprober`** onto `ams/` — delete the ~150 lines of
   duplicated wire code; plcprober keeps its verdict/report logic.
9. **`ams/README.md` + gates** — public API + wire-format summary
   (parity with client/server/router READMEs); gofmt, vet,
   `go test -race ./...`, staticcheck.

### Phase 2 — CLI: `cmd/adstool` (steps 10–16)

Shape mirrors the C++ tool:

```
adstool [global options] <target[:port]> <command> [command options]
```

10. **Skeleton (`cmd/adstool/main.go`)** — global flag parsing, target
    parsing (`netId[:port]`: AMS NetId, or a plain IP resolved via
    `ams.RemoteNetId`; default AMS port 851 = PLC, same as C++),
    command dispatch table, `--help`/`--version`.
11. **Global options** — `--gw` (router `host:port`, default: target
    host + :48898), `--tls-gw/--tls-ca/--tls-cert/--tls-fingerprint/
    --tls-credentials` (map onto the existing Secure ADS support),
    `--log-level` (existing `logging/` package), `--connect-timeout`,
    `--retry N`, `--help`, `--version`. `--localams` is dropped (no
    local AMS driver concept in Go — always goes through a router).
12. **Connect helper** — dial router, bind target, optional TLS;
    wrapped in the `--retry` loop. Exit codes follow `main.cpp`:
    0 on success, non-zero on ADS error.
13. **TCP-session commands** — all land on existing `client/` APIs, no
    new protocol work needed:

    | adstool command | Go API |
    |---|---|
    | `state [--compare <state>]` | `ReadState` |
    | `plc read-symbol <name>` / `write-symbol <name> <value>` | `ReadAny` / `WriteAny` |
    | `plc show-symbols` | `ListSymbols` (+ `ReadSymbol` per symbol) |
    | `var [--type] <name>` | `ReadAny` + `ReadSymbol` type info |
    | `raw [--read=N] <ig> <io>` | `Read` / `Write` / `ReadWrite` (indexGroup, indexOffset) |
    | `file read\|write\|delete\|find\|rename` | `OpenFile`+`File` I/O, `DeleteFile`, `Find`, `RenameFile` |
    | `startprocess [--directory] [--hidden] <app>` | `StartProcess` |
    | `sysserv reconfig [--timeout]` | `WriteControl` (RECONFIG) |

14. **UDP commands** — `addroute --addr --netid [--password]
    [--username] [--routename]`, `netid`, `fingerprint`: thin wrappers
    over the Phase 1 `ams/` calls (no TCP session needed, UDP only).
15. **Per-command files + output** — `state.go`, `plc.go`, `var.go`,
    `raw.go`, `file.go`, `startprocess.go`, `sysserv.go`, `route.go`
    (the three UDP commands); table/text output formatting consistent
    with the C++ tool's output.
16. **Tests + `cmd/adstool/README.md`** — arg-parsing table tests
    (target forms, option defaults), command smoke tests against a
    fake; README with usage examples. **Deferred commands** (device-
    specific index groups AdsLib itself does not wrap — each needs its
    own investigation, none blocks PLC access): `dc-diag`, `ecat
    list-masters/list-slaves`, `license`, `pciscan`, `registry`,
    `rtime`. Listed so the gap vs. the C++ tool is explicit and
    deliberate.

### Phase 3 — verification (steps 17–20)

17. **E2E against the Go stack** — `cmd/adsrouter` + `cmd/adsserver`:
    state/raw/file/symbols/startprocess commands work against the Go
    server today. `netid`/`fingerprint`/`addroute` need a UDP :48899
    service on the Go router — optional small add-on (reuse the Phase 1
    codec server-side) giving the discovery + route commands real test
    coverage without a PLC.
18. **Real PLC** — chicken-and-egg on the route: add it once via
    TwinCAT XAE SYSTEM→Routes (or from any machine already routed),
    then `adstool` manages routes for the rest of the fleet. Ties into
    the pending realtc verification in the checklist below.
19. **Gates** — standard suite (gofmt, vet, `go test -race ./...`,
    staticcheck, cxx harness) + `GOOS=windows` build — the tool's
    primary consumer is the user's Windows workstation.
20. **Docs** — root README gains an `adstool` section (install, target
    syntax, examples); `ams/` added to the per-package roadmap table
    above once the package lands.

## Real-PLC AMS route block — resolved (2026-12-29)

Target: notebook with PC-based TwinCAT runtime, IP `192.168.0.8`,
real AMS NetId `192.168.56.1.1.1` (VirtualBox host-only subnet —
*not* IP-derived; the earlier `192.168.0.8.1.1` guess was wrong).
Workstation: Arch Linux, `192.168.0.33`, AMS NetId `192.168.0.33.1.1`.
The sandbox reaches the LAN over TCP (policy-allowed); UDP broadcast
discovery stays a sandbox limit. All live-PLC verification below ran
from the sandbox against `192.168.0.8`.

- [x] ✅ **ADDROUTE protocol verified against the Go router**
      (2026-12-29): the router gained an opt-in UDP ADDROUTE responder
      (`router/addroute.go`, `EnableUDPAddRoute` before `Start`; stderr
      logging via the existing `Logging(bool)`, passwords never logged).
      The real `adstool` adds a route on it — logged exchange
      `req netid=… addr=… user=…` → `reply … code=0` — and a subsequent
      read through the installed route returns the server value
      (`integration/adstool/addroute_test.go`, cxx suite). Tool and wire
      format are proven correct; the notebook reject below is therefore
      a PLC-side policy/credential issue, not a protocol mismatch.
- [x] ✅ **`addroute` rejected with exit=4 — superseded.** `adstool
      192.168.0.8 addroute --addr=192.168.0.33 --netid=192.168.0.33.1.1
      --username=admin --password=1` → exit 4 (router error tag verbatim,
      `AdsLib.cpp:181`; reproduced with `admin`/`Administrator`;
      `--log-level=0` prints nothing — the reject path does not log).
      Protocol side proven correct 2026-12-29: the identical command
      shape succeeds against the Go router (✅ item below), so the
      reject was the notebook router's policy/credential handling.
      Resolved by adding the route manually in XAE (next item), which
      skips the credential path entirely.
- [x] ✅ **Route added on the notebook** via XAE → SYSTEM → Routes:
      NetId `192.168.0.33.1.1`, address `192.168.0.33` (2026-12-29).
- [x] ✅ **TwinCAT config activated, runtime in RUN** (2026-12-29):
      AdsState 5, router answering; XAE is installed on the notebook
      (form-factor question settled — the XAE route path is the one
      that was used).
- [x] ✅ **Connectivity verified — root cause of the 1861 timeouts
      found:** the notebook router drops frames whose *source* NetId
      has no return route. `adstool` derives its source NetId from the
      local IP (in the sandbox: the Docker IP `172.17.0.5.1.1` —
      unrouted → `1861` for every target, real *and* bogus, in ~1s).
      `--localams=192.168.0.33.1.1` (claiming the routed NetId) fixes
      it: `plc read-symbol "MAIN.byByte"` returned `44`. Routing is
      bidirectional — the target route gets the request there, the
      source route gets the reply home.
- [x] ✅ **plcprober + plcclient + realtc all run against the live
      PLC** (2026-12-29): plcprober read-only Result OK →
      `cmd/plcprober/report.md` (RUN, device info, 29 symbols, value
      reads) — via the Go-router tunnel *and* direct; plcclient 94
      PASS / 1 FAIL on both paths (the FAIL — OPC.UA.DA — resolved
      below; now 95/95); realtc suite fully green through
      the tunnel. New pieces that made this possible:
      `client.DialDirect`/`DialDirectTimeout` (plain TCP to a real
      router, no PortConnect — real routers reject the `0x1000`
      magic — caller claims a routable source NetId+port; the Go-router
      `Dial` path stays), `cmd/adsrouter -log` (opt-in stderr protocol
      logging), `-direct/-localams/-localport` flags on plcprober +
      plcclient, and a realtc test fix: pushed notification samples
      carry `hNotify`, not the symbol handle (reference:
      `NotificationDispatcher.cpp`).
- [x] ✅ **OPC.UA.DA attribute round-trip verified** (2026-12-29): the
      user declared `{attribute 'OPC.UA.DA' := '1'}` on `MAIN.stTest` in
      the live XAE project (not `byWord`) and re-activated. Finding:
      TwinCAT files POU *variable* attributes on the **data-type upload
      (0xF00E)** — on the `stTest` member — not the flat symbol list, so
      the symbol-only plcclient check was a false negative. Fixed: the
      check now scans symbols *and* the data-type tree recursively
      (`findDataTypeAttr`, `cmd/plcclient/main.go`); `plc/MAIN.TcPOU`
      aligned to `stTest`. plcclient now **95/95 PASS**.
- [x] ✅ **Secure ADS (TLS) verified against the real PLC**
      (2026-12-29): inbound interop proven — the vendored `adstool`
      rebuilt with `-DBHF_ADS_TLS` (Beckhoff TLS client) completed the
      full Secure ADS handshake against the Go router TLS server and
      read the real PLC (`MAIN.byByte`→44, state→5). Outbound (Go TLS
      client → notebook router) is a **known limitation**: that endpoint
      accepts only `TLS_DHE_RSA_WITH_AES_256_CBC_SHA256` (0x006B) and Go
      `crypto/tls` has no DHE suites — no overlap, so an uplink dial can't
      negotiate. Details + probe matrix: `SECURE_ADS_SPEC.md` §6.3, §14
      item 5.
- [x] ✅ **Router: precise codes for route dial failures**
      (2026-12-29): `dispatchRemote` no longer flattens every
      `ensureConn` failure to `ErrMissingRoute`. `route.dial()` now
      wraps failures in a `dialError` sentinel; `dialErrCode` maps
      them — TLS routes → `ErrTlsSend` (0x001D), refused TCP →
      `ErrPortNotConnected` (0x000D), other TCP failures →
      `ErrHostUnreachable` (0x001B); missing/closed routes still
      report 0x0007. The notebook cipher-mismatch scenario now
      surfaces as `ErrTlsSend` instead of a misleading "missing
      route". Tests: `TestDispatchRemoteDialRefused`,
      `TestDispatchRemoteTLSDialFails`, `TestDialErrCode`.

## Secure ADS — full-support gap list (2026-12-29)

Compared the current Beckhoff Secure ADS docs (Infosys
`tc3_grundlagen/10696077451` + sub-pages, fetched 2026-12-29) against
TE1000 v1.2 (2020) and against the shipped router. The docs are
**unchanged since TE1000 v1.2** — same SSC/PSK/CA key modes,
Unidirectional routes, SecureOnly, Disable-listener toggles, and
connection Logging — so no spec re-research is needed. What remains
for *full* Secure ADS parity is the list below. Already shipped
(S1–S4, `SECURE_ADS_SPEC.md` §13): SSC/fingerprint + SharedCA modes,
IgnoreCn, inbound credentials (`AllowedUsers`) + route-add auth.

- [ ] **PSK mode (S5)** — decided 2026-12-23: documented gap, not
      implemented. The C++ reference ships no PSK client, Go
      `crypto/tls` has no external-PSK hook, and TwinCAT's PSK wire
      behaviour is unestablished. Revisit only if a PSK peer appears.
- [ ] **Unidirectional routes** — a route marked `Unidirectional`
      (TlsConnectInfo Flags bit 128 per the spec) must refuse inbound
      ADS *requests* over a send-only route. Not implemented; the route
      table has no such flag or behaviour yet.
- [ ] **SecureOnly** — accept only Secure ADS (TLS) connections and
      reject plain AMS. Not implemented.
- [ ] **Disable-listener toggles** — TE1000 "Abschalten von ADS":
      `DisableAdsTcpListening`, `DisableAdsTlsListening`,
      `DisableAdsDiscovery`. Not implemented; the router always binds
      the plain listener (and the TLS listener when `Tls` is
      configured), with no toggle to turn either off.
- [ ] **Failed-connection event logging** — a dedicated event-log entry
      for failed Secure ADS connection attempts. Generic protocol
      logging exists (`cmd/adsrouter -log`); the secure-failure event
      does not.
- [ ] **Client-direct secure mode (S6a)** — a Go client dialing a
      router over TLS directly. Blocked in practice by the notebook's
      DHE-only cipher list (§6.3); revisit once the server-side cipher
      config allows a modern suite.
- [ ] **Hardware keys (pkcs11/TPM) (S6f)** — out of scope: impossible
      under the stdlib-only / no-CGO rule.

Spec reconciliation (done 2026-12-29): `SECURE_ADS_SPEC.md` updated to
the shipped shape — status header + §13 intro/phase statuses (S1–S4
implemented, S5 decided gap, S6 tracked here), §12.2 shipped config
schema (inbound identity + `AllowedUsers` under `AmsRouter.Tls`, no
`Servers` array), §12.3 mapping table, §14 items 3/6. The per-route
`DialTimeoutMs` knob was removed the same day (unofficial extension;
commits a364c6f → a8f687a).

## Router hardening — zombie route-conn eviction (done 2026-12-29)

Approved and implemented 2026-12-29. `ensureConn`
(`router/route.go`) had no health check and the route read loop
cleared a conn only on EOF, so a peer that keeps the TCP connection
open but abandons its request state left a zombie route conn that
was never replaced — requests over it hung to the 30 s pending
deadline and surfaced as `0x745` (ErrSyncTimeout), the notebook
failure from the 09:26–09:28 degradation window. The reaper
(`startReaper`/`reapPending`) dropped expired pending entries
silently — no miss attribution, no eviction.

- [x] Per-route-conn miss counter: `amsConn.misses atomic.Int32`,
      reset on every received frame (both plain and secure read
      loops, route conns only). `pendingReq` now carries the
      `route`/`routeConn` it was sent on (set only in
      `dispatchRemote`), so the reaper can attribute each expired
      drop. K = `maxConnMisses = 3` (const): three consecutive
      30 s timeouts with zero frames is an unambiguous zombie;
      K=1 would redial-storm a merely slow peer.
- [x] Reaper attribution: `reapPending` increments the owning
      conn's counter per expired pending; at the limit the conn is
      collected and evicted *after* `r.mu` is released
      (`route.evictConn` takes `rt.mu` — the two locks are never
      nested). `evictConn` is identity-checked and idempotent: it
      only closes the conn if it is still the route's live one,
      logs the eviction, and the next request redials lazily via
      `ensureConn`.
- [x] Lifecycle + tests + gate: the reaper already runs from
      `bind()` (Start and Run) and exits on Stop — no new wiring
      needed. Tests in `router/route_evict_test.go`:
      `TestRouteConnEvictedAfterMisses` (zombie peer evicted after
      K misses, next request redials) and
      `TestRouteConnMissesResetByFrames` (a received frame resets
      the counter; one expired pending cannot evict a live conn).
      The tests drive `reapPending()` manually instead of swapping
      a package-level interval — an earlier var-swap version raced
      a reaper goroutine leaked from an earlier test (found by
      `-race`). Full gate green: gofmt / vet / `go test -race
      ./...` / staticcheck / `-tags cxx` harness.

Not included (decided): failing not-yet-expired pendings at
eviction — `pendingReq` lacks the original header fields to build
error responses; the benefit is the fresh redial on the *next*
request, and hung requests still expire silently as before.

## Release tooling & verification (queued 2026-12-29 — start any time)

User-queued 2026-12-29. All points may be started at any time, in
any order; each is self-contained.

- [x] **`cmd/adsrouter` release readiness + console help** (done
      2026-12-29). `cmd/adsrouter/help.go` renders the full console
      help: CLI flags (`-config`, `-log`), the complete config schema
      verbatim from `router/config.go` (`AmsRouter.Name/NetId/TcpPort/
      TlsPort`, the `Tls` block — Mode/Fingerprint/CertFile/KeyFile/
      CaFile/IgnoreCn/Username/Password/Hostname/AllowedUsers — and
      `RemoteConnections` with per-route TLS), the fixed client-port
      pool note (30000–30127, `ads.PortBase`/`NumPortsMax` constants,
      not configurable) and usage examples. Help tokens `-h`, `-help`,
      `/h`, `/help`, `help` are matched before flag parsing, so both
      console spellings work on every platform (Windows `/`-prefixed
      flags included); unknown flags print flag's error plus the rich
      help via `flag.Usage`. C++ router help audit: the vendored
      `third_party/ADS` is client-only — there is no C++ router in the
      repo to audit against, so the help documents the shipped schema
      as-is. Key refinement over the original plan: an **explicitly
      named** missing `-config` file is an error + help (exit 1) — a
      mistyped path no longer silently falls back to zero-config —
      while a missing *default* `config.json` keeps the intentional
      zero-config defaults (`router.NewRouter` fallback, quickstart
      convenience). Invalid configs (bad JSON, port out of range, bad
      `Type`, duplicate NetId) print error + help too. README gained
      an "adsrouter (AMS router CLI)" section. Tests:
      `cmd/adsrouter/main_test.go` — help-token matching, schema
      coverage of the rendered text, `explicitString` visited
      tracking, missing/explicit-config and four invalid-config cases
      (all fail before any bind, so they are deterministic without a
      free :48898). Binary smoke-verified: every help spelling → full
      help on stdout exit 0; explicit missing config → error + help on
      stderr exit 1; unknown flag → error + rich help exit 2.
- [ ] **`cmd/adstool` — Go rebuild of the C++ AdsTool.** Port the
      vendored C++ AdsTool console tool (`third_party/ADS`) onto the
      Go client/router stack: same subcommands and the same AMS
      NetId/address syntax. Steps: inventory the C++ tool's
      commands; map each onto the existing Go client API; implement
      under `cmd/adstool/`; diff behavior against the C++ binary on
      the sample server; keep the C++ harness as the parity oracle.
- [ ] **Standalone releases in the build pipeline.** The Release
      workflow must publish `adsrouter` and `adstool` as standalone
      release assets alongside the library, for the existing target
      matrix (linux/darwin × amd64/arm64). Steps: extend
      `.github/workflows/release.yml` to cross-compile both cmd
      binaries per target; attach them to the GitHub Release; verify
      with a manual dispatch run.
- [ ] **Unit-test coverage: Secure ADS, add-route, connection.**
      Dedicated suites proving: (a) Secure ADS — TLS handshake,
      fingerprint/CA credential checks, `AllowedUsers`, secure
      request/response round-trips through the router; (b) add-route
      — AddRoute/DelRoute semantics, refcounts, re-point errors,
      route-table behavior; (c) connection — client connect/
      disconnect, port allocation 30000–30127, router registration,
      zombie-conn eviction (new). Steps: inventory existing coverage
      (`router/tls_*_test.go`, `route_test.go`, `port_test.go`),
      fill the gaps, keep names suite-scoped.
- [x] **Real-PLC benchmark: Go vs C++ ADS client** (done
      2026-12-29). Go side: `integration/realtc/realplc_bench_test.go`
      (`-tags realtc`, env-gated like the rest of realtc — skips
      without `REALTC_NETID`; writes gated behind
      `REALTC_ALLOW_WRITE`). C++ side: `benchmark/cxx/plc_bench.cpp`
      (built by `benchmark/cxx/build.sh`), driving AdsLib against the
      same PLC through the same tunnel router, read-only by design,
      same CSV format as the local harness. Cells: deviceinfo, state,
      read_name (0xF004), read_hnd (0xF005); symbol size probed via
      0xF009 and clamped like the Go side's `readSize`.

      **Result (2026-12-29, live PLC "Plc30 App" v3.1 b2144 via the
      tunnel, 3 s measured windows, back-to-back runs):**

      | Cell | Go mean (ns/op) | C++ p50 | Δ |
      |---|---|---|---|
      | read_name | 3,014,880 | 3,018.6 µs | ~0% |
      | read_hnd | 2,986,018 | 3,020.6 µs | Go +1.1% |
      | state | 2,962,573 | 3,064.6 µs | Go +3.3% |
      | deviceinfo | 2,961,356 | 2,988.8 µs | Go +0.9% |

      **Gap analysis: parity.** The ~3 ms/op is entirely network-bound
      (sandbox → tunnel router → notebook PLC); client-library
      overhead is tens of µs and vanishes into the link. The 1.41×
      geomean Go advantage from the local loopback harness
      (benchmark/README.md, run 2026-12-28g) does not survive a WAN
      path. C++ p99 (4.3–4.6 ms) vs p50 (~3.0 ms) shows the residual
      variance is link jitter, not client behaviour.

      **Wire discovery:** the real PLC rejects the plain-READ
      name-tail shape for 0xF004/0xF009 (`0x701` service not
      supported) — both require CmdReadWrite with the NUL-terminated
      name in the write data, exactly what the Go client sends
      (client/read.go, client/symbol.go). The synthetic Go server
      accepts both shapes, so the local harness's C++ side (plain
      READ + name tail) never caught the difference; plc_bench uses
      the Go shapes.

      Remaining (not covered by this pass): write-latency parity
      against the PLC (Go-side benchmark exists, gated; C++ side is
      read-only by design) and notification delivery rate vs the
      PLC. Both need an invasive-write or notification window on the
      live PLC — run them when a maintenance window allows.

## First release checklist

Everything needed before tagging a first (1.0.0) release:

- [x] **LICENSE file (GPL-3.0)** at repo root (added 2026-12-27) + README
      license section; vendored `third_party/ADS/LICENSE` (MIT) stays as-is.
- [ ] **Version bump:** deferred — the first release was reverted on
      2026-12-27 (staying in pre-release): `VERSION` stays
      `0.5.0-pre-20261223`, the CHANGELOG section stays `[Unreleased]`.
- [x] **Client API cleanup** (decided 2026-12-27, done 2026-12-27):
      `LocalAddr` → `localAddr` private, `Dial`/`DialTimeout` share
      `dialGateway`+`attachConn`, lifecycle extracted to `connection.go`.
- [x] **RPC struct-based API** (option 1) replacing `InvokeRpcMethod`
      (done 2026-12-27): `client.InvokeRpc(path, method, in, out any) error`
      in `client/rpc_struct.go`; struct fields map positionally onto the
      0xF00E declaration, first `out` field = return value; all shape
      validation pre-wire. Old `...any` API removed. README + integration
      tests updated.
- [x] **client/test/ folder** for unit tests (white-box files stay
      in-package; see Client roadmap usability section).
- [x] **Handle API rename** (decided 2026-12-27, done 2026-12-28):
      `client.CreateVariableHandle` → `client.CreateHandle`,
      `client.DeleteVariableHandle` → `client.DeleteHandle`. Client
      package, internal callers, all test suites, client README +
      roadmap updated; the C++ harness keeps the AdsLib names.
      Breaking rename — done before the v1.0.0 tag.
- [x] **Read-into-buffer API** (done 2026-12-28): additive `ReadInto`/
      `ReadByHandleInto`/`ReadByNameInto` decode the read response straight
      into a caller buffer, and `ReadWriteInto`/`ReadWriteByHandleInto` do
      the same for the CmdReadWrite read-back (see the roadmap sections
      above). New public API landed before the v1.0.0 tag; existing read
      methods and the wire format unchanged.
- [x] **macOS support items** (see macOS section): nproc fallback,
      `macos-latest` CI matrix, darwin release targets.
- [x] **README parity:** `server/README.md` and `router/README.md`
      written (public API + config format, matching `client/README.md`);
      root README links updated; main README slimmed to a short overview
      2026-12-28 (`470e047`).
- [x] **Full validation gate:** gofmt, vet, `go test -race ./...`,
      C++ harness (`-tags cxx`), golangci-lint, staticcheck — all green
      (2026-12-27: harness 55 PASS / 0 SKIP / 0 FAIL).
- [ ] **Git tag** `v1.0.0` + release workflow run — deferred: the first
      release was reverted on 2026-12-27 (GitHub release and remote tag
      deleted, local tag removed; staying in pre-release). Both workflows
      are manual-dispatch only (commit `eacc4ea`): CI on workflow_dispatch
      plus workflow_call, Release with a required tag input. The earlier
      tag-triggered runs died with `startup_failure` (0 jobs, ~1s — same
      signature as the v0.5.0-pre attempt); if a future manual run fails
      the same way, check Settings → Billing → Actions for exhausted
      minutes (a 0s/zero-job startup_failure on a valid file is the classic
      billing fingerprint).
- [ ] **Final real-TwinCAT re-verify on Windows** — the last step
      before tagging v1.0.0. The sandbox ran the suite green against
      the live PLC (2026-12-29) through a Go-router tunnel
      (`RemoteConnections` to `192.168.0.8`); the Windows-native run
      remains. On the Windows machine:
      `go test -tags realtc ./integration/realtc/` with
      `REALTC_NETID` set. Manual spot-checks: `cmd/plcclient` (read/write/
      state/notify against the live router+PLC); the PLC-side test symbols
      are importable native `.TcPOU`/`.TcDUT` files in `cmd/plcclient/plc/`
      (the old `realtc_test_symbols.st` sheet is gone — XAE cannot load it;
      the XML files are the single source). Covers DEVICE_INFO, state read,
      reads/writes (name, handle, raw, typed, atomic ReadWrite), symbol
      info/upload/download, notifications (cycle + on-change), RPC, file
      service, and process spawning; invasive tests are env-gated
      (REALTC_ALLOW_WRITE/FILE/PROC/DOWNLOAD, REALTC_RPC/STRUCT/ARRAY; the
      on-change notification test is write-gated — it needs a write to
      trigger a change).
      Background (from the client transport rework): the synchronous
      `request` replaced the async transport after a Windows failure; the
      working theory is the OpenPort handshake was at fault, not the async
      transport — confirm here with Connect + CreateHandle +
      Read/Write + a notification subscription against the real router. If
      the channel-based `request` regresses on Windows, the fallback is the
      inline push-demux variant (keep `request` synchronous but skip/serve
      `CmdDevNote` frames until the matching response arrives).

Tag hygiene (2026-12-28): the old `0.0.0.1` tag was deleted (local +
remote). It is not valid Go semver (no `v` prefix, four components), so Go
ignored it and `@latest` resolved to a pseudo-version; no GitHub Release
was attached to it. The local `v0.5.0-pre-release-2026-12-23` tag stays
local (never pushed; valid semver, pre-release).
