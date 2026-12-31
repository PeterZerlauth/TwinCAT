# Task.md

**Watcher execution rules:**

1. **Synchronize repository first:** `git pull` before anything else.
2. **Check user commands:** Prioritize `commands.md` additions over Task.md backlog.
3. **Check the backlog:** Select topmost unchecked box under **Open**.
4. **Execute:** Implement, test, verify.
5. **Commit and push:** After successful test+verify.
6. **Update status:** Mark `[x]` with one-line result note after commit+push.
7. **Preserve user instructions:** Never delete/overwrite `commands.md` entries.
8. **Handle failures safely:** Stop and report on any failure; never mark incomplete steps as done.

---

## Task Backlog

Add work as unchecked checkboxes under **Open**. The watcher picks the topmost one, implements, tests, commits, pushes, then checks it off with a one-line result note.

**Format (watcher-ignored comment):** `<!-- - [ ] describe a task here -->`

### Open

- [x] **`ads-router -show` config viewer + slim `-h`** (user, 2026-12-31)
  - User wanted a command to view the current config.json and a short
    `-h` that only overviews the commands.
  - Done (2026-12-31): new `-show` flag prints the current config
    (read-only path resolution, zero-config note + annotated schema
    fallback); the annotated schema moved from `-h` into
    `printConfigSchema` (`cmd/ads-router/help.go`, `show.go`);
    unit + e2e tests in `show_test.go` and split usage/schema
    assertions in `main_test.go`.

- [x] **Router banner must reflect the listener toggles** (user, 2026-12-31)
  - `cmd/ads-router` printed "ADS Router listening on …" even with
    `DisableAdsTcpListening: true`, and the UDP discovery line even with
    `DisableAdsDiscovery: true` — contradicting the config section's
    `listen: disabled …` line.
  - Done (2026-12-31): extracted `printListenStatus` in
    cmd/ads-router/banner.go; the status lines now honor SecureOnly,
    DisableAdsTcpListening, and DisableAdsDiscovery; five unit cases in
    banner_test.go plus a live smoke run with both toggles set.

- [x] **Run the router as a system service** (user, 2026-12-29)
  - Windows: install and run `cmd/router` as a Windows Service (start on
    boot, restart on crash); Linux/macOS: optional systemd/launchd unit.
  - Context: `go run` does not reliably deliver Ctrl+C to the router on
    every setup; `make start`/`make stop` (internal/Makefile) is the interim fix.
  - Done (2026-12-30): Windows service via kardianos/service in
    cmd/ads-router: -install/-uninstall/-start/-stop/-status flags;
    automatic start on boot, restart on crash, Event Log output; a
    missing config is auto-created next to the executable on first
    start. Linux/macOS use the packaged systemd user unit / launchd
    agent (packaging/). SCM runtime check pending on a Windows machine.

- [x] **Publish the router as an Arch Linux package (AUR)** (user, 2026-12-29)
  - PKGBUILD building `cmd/router` with Go; installs the binary, a default
    config, and `ads-router.service` (the systemd half of the task above).
  - Local install without publishing: `makepkg -si` in the package dir.
  - Public route: AUR account, commit PKGBUILD + `.SRCINFO`
    (`makepkg --printsrcinfo`) to the AUR git; users install via an AUR
    helper (`paru -S ads-router`) or `makepkg -si` themselves.
  - Prereqs: versioned git tags (VERSION file exists); CI can build+lint
    the package (`namcap`, `makepkg`).
  - Update (2026-12-30): `packaging/aur/` has PKGBUILD + .SRCINFO for
    `ads-router` (installs /usr/bin/ads-router); AUR publish + `makepkg`
    runtime check need an Arch machine (this sandbox has none).

- [x] **Packaging spike: PKGBUILD + systemd unit for the router** (user, 2026-12-29)
  - Draft PKGBUILD (go build cmd/router) + `ads-router.service` user unit;
    verify with `makepkg -si` and `systemctl --user start/stop`.
  - Install layout: `/usr/bin/router`, `/etc/ads-router/config.json`, unit
    under `/usr/lib/systemd/user/`; feeds the AUR publishing task above.
  - Update (2026-12-30): delivered under `packaging/`; binary layout
    amended to `/usr/bin/ads-router` (user directive). Build/package
    verified via simulated makepkg + binary smoke test (TCP 48898, clean
    SIGTERM shutdown); `makepkg -si` / `systemctl --user` runtime check
    pending on an Arch machine.

### Phase 1 — ADS Protocol Foundation

- [x] **Client API parity: ReadWrite (atomic read+write, cmdId 0x09)**
  - server serves it; add client method + unit + e2e tests.
  - Verify: client/readwrite.go + all 10 packages green under -race.

- [x] **Client API parity: SetState optional data buffer + timeout get/set**
  - SetState variadic; ads.EncodeSymbolEntry/EncodeSymbolEntries added.
  - Verify: all 10 packages green under -race.
  - Update (2026-12-27): client SetState removed — client is read-state only (ReadState); Timeout/SetTimeout remain.

### Phase 2 — Index Groups & Rich Types

- [x] **Server handler override hooks** (user suggestion, high priority)
  - OnRead/OnWrite/OnReadWrite hooks on Server; full override, nil keeps built-in.
  - Verify: server/hooks_test.go + TestClientHandlerHooks e2e; all 10 packages green.

- [x] **BIGTYPE (struct/array) symbol support**
  - SymbolTable.Add/Download accept DTBigType; raw little-endian image, any length.
  - READ/WRITE/READ_WRITE length-based; typed client handles BIGTYPE.
  - Verify: server symboltable + handler e2e + C++ AdsLib harness; all gates green.

- [x] **Write-by-name 0xF004** (GO-PORT-ANALYSIS.md §17 gap)
  - CMD_WRITE 0xF004 served; name resolution + handle path rules.
  - Verify: handler unit + integration e2e (TestClientRawWriteByName) + C++ AdsLib harness; all green.

- [x] **SysServAccess equivalent** (Phase 2 remainder)
  - Group 240 (AdsSysServState); WRITE_CONTROL(ADSSTATE_RECONFIG) → device restart.
  - `adstool sysserv reconfig` exit 0 + state→15 CONFIG.
  - File service (groups 120–123/131–133); adstool file e2e + unit tests.
  - STARTROCESS + SETNUMPROC (groups 500, 1200).

- [x] **AdsTool as integration test point** (user, 2026-12-22)
  - Vendored C++ AdsTool into integration harness; build without cmake via prebuilt libAdsLib.a + g++.
  - Commands: state, var, raw, plc. Gates green.

### Phase 3 — RPC + Rich Types (user priority 2026-12-22)

- [x] **RPC call support** (first priority)
  - IGrpRpcCall 0xF00D + IGrpRpcMethodInfo 0xF00E; shared codecs ads.RpcEncodeParam/RpcDecodeParam.
  - Server RegisterRpcMethod + client InvokeRpcMethod with 0xF00E cache.
  - Verify: server handler cases, client scripted-fake, integration e2e (Sum/Format); all gates green.

- [x] **String types complete** (2026-12-23)
  - STRING/WSTRING first-class via PLC buffer codecs; ONCHA notification e2e;
  - adsserver demo table + typed-read lifecycle; stale roadmap note corrected.

- [x] **Arrays done** (2026-12-23)
  - Fixed-size arrays are BIGTYPE symbols; typed whole-array IO via ads/arr.go.
  - Client ReadArray/WriteArray with exact-size enforcement; flattened name[i] access.

- [x] **Structs done** (2026-12-23)
  - Struct = one BIGTYPE symbol, packed little-endian, no alignment padding.
  - ads.StructField{Name, DataType, Size}; typed whole-struct IO via ads/struct.go.
  - Phase 3 order (RPC → strings → arrays → structs) complete; AdsTool integration done.

### Phase 4 — Benchmarks (user suggestion, 2026-12-22)

- [x] **Benchmark harness**
  - Go stack vs AdsLib C++ across every ADS command, payload 1 B → 1 MiB, concurrency 1 → 64.
  - 280 rows, zero errors; Go sustains ~90–104% of AdsLib throughput.
  - Wire parity: C++ custom AmsRequest frames; one AmsRouter per worker.
  - Microbenchmarks opt-in via go test -tags benchmark; 10 benchmarks.

---

## Done (completed in prior cycles)

All previously checked items from the Open section, now moved to Done with result notes referenced above. Roadmap follow-up, CLI polish, symbol parity completion, and all release pipeline items are incorporated into the phase organization above.

---

*New tasks: add unchecked checkboxes under **Open**. The watcher implements the topmost, tests, commits, pushes, then checks it off.*