# Task.md

Task backlog for the OpenCode watcher (runs hourly, steers the TwinCAT session).
Add work as unchecked checkboxes under **Open** — the watcher picks up the topmost
one, implements it, tests it, commits and pushes, then checks it off with a one-line
result note.

Format (kept inside this comment so the watcher ignores it):
<!-- - [ ] describe a task here -->

## Open

- [ ] Client API parity: add ReadWrite (atomic read+write, cmdId 0x09) to the client package — the server already serves and tests it (server/handler.go handleReadWrite); C++ equivalent is AdsSyncReadWriteReqEx2 / AdsDevice::ReadWriteReqEx2. Add the client method, unit tests (scripted router) and an e2e test (integration/client); verify (gofmt -l, go vet, go test -race -count=1 ./..., staticcheck ./...).
- [ ] Client API parity: SetState optional data buffer (C++ AdsSyncWriteControlReqEx takes one; ours sends dataLen=0), client-side symbol download (server serves 0xF00A), timeout get/set (C++ AdsSyncGet/SetTimeoutEx).
- [ ] Typed AdsVariable<T>-style helpers (phase 2): object-style typed variable API on top of the existing ReadTyped/WriteValue.
- [ ] Secure ADS (TLS) (phase 2): TlsConfig/TlsSocket semantics documented in GO-PORT-ANALYSIS.md §10.
- [ ] Phase 2 remainder: more index groups (beyond 0xF003–0xF00C), file access (AdsFile/SysServAccess equivalent).

## Done

- [x] Roadmap follow-up: look at roadmap.md and work through what is left, topmost first. — result: merged both open PRs into main — PR #1 (a347869, router review follow-ups; its Task.md conflict resolved by keeping main's, dropping the stale "Open a pull request every hour" task that existed only on the branch) and PR #2 (dbc1327, client device notifications: Notifications/DelNotification + push demuxing; resolved the two doc-staleness conflicts in GO-PORT-ANALYSIS.md and server/roadmap.md and refreshed the stale Final Conclusion). Merged tree verified: gofmt/vet/staticcheck clean, go test -race -count=1 ./... all 10 packages green. Remaining roadmap items split into the Open tasks above.

- [x] CLI polish: cmd/adsrouter, cmd/adsserver, cmd/adsclient flags (--netid, --listen, --route, --name, --value, …) and clean error output (roadmap.md, Milestone 4 — CLI polish). — result: flags settled by the config-file design decision (2026-12-22 amendment): adsrouter stays config-driven (no --netid/--route flags), adsserver keeps -port/-name, adsclient keeps -port + subcommands. Fixed the real defect: adsclient dialed the router before validating the command — resolveCommand now validates args and setstate values (0-19 per AdsDef.h ADSSTATE_MAXSTATES, matching server.SetState's boundary) before any dial; adsrouter.run takes the signal channel as a parameter for testability. All three cmd packages got their first tests (parsing tables, dispatch, config errors, bind conflict, signal shutdown, e2e mainRun/serve over in-process routers); full suite green under -race.
- [x] Symbol parity completion (0xF007 / 0xF008 / 0xF00A) — result: server serves the full 0xF003–0xF00C range: 0xF007 {DataType,Size}, 0xF008 version 1, 0xF00A download blob via new SymbolTable.Download (atomic, in-place updates, stable handles); new tests in server/handler_test.go (Download 100% covered, server/ 93.4%); docs updated; suite green under -race.
- [x] Review the comments I have recently modified, identify the suggested improvements, and implement the necessary changes. Test the changes and commit and push the completed work. — result: implemented the inline-comment suggestions: router.NewRouter(configPath) now loads the JSON config + routes internally (SeedRoutes → LoadRoutes; new ListenAddr/RouteCount accessors; cmd/adsrouter simplified to NewRouter → signal→Stop → Run with a "press Ctrl+C to stop" hint; the broken comment that kept origin/main from building is fixed), and server gained AddSymbol/Symbols() (used by adsserver's sample table). Full suite green under -race; live TCP smoke test passed.
- [x] Implement the user's code notes: client.NewClient() + simplified cmd/adsclient; server.AddReadOnlySymbol + cpp interop test — result: client.NewClient() dials the localhost router (127.0.0.1:48898) with the 5s default timeout; cmd/adsclient drops -gateway/-timeout (router is always localhost); server gained AddReadOnlySymbol (writable=false, write attempts get ADSERR_DEVICE_ACCESS_DENIED) and the C++ interop test now uses AddSymbol/AddReadOnlySymbol directly. Suite green under -race.
- [x] Create a README.md in the root folder — result: root README.md with project intro, package layout table, quickstart (router + demo server + client commands), sample symbol table, router JSON config example, library usage snippet, server feature list (services + index groups + notifications), documentation pointers, and dev commands.
- [x] Full client API validation — result: client/api_test.go (scripted-router unit tests: dial family, every public method, all error branches, readLoop/request failure paths) + integration/client/api_test.go (e2e API matrix over real TCP verifying the server's symbol table and state); client/ coverage 34.5% → 100% (e2e alone drives 77.9%); suite green under -race.
