# Task.md

Task backlog for the OpenCode watcher (runs hourly, steers the TwinCAT session).
Add work as unchecked checkboxes under **Open** — the watcher picks up the topmost
one, implements it, tests it, commits and pushes, then checks it off with a one-line
result note.

Format (kept inside this comment so the watcher ignores it):
<!-- - [ ] describe a task here -->

## Open

- [ ] Full client API validation: end-to-end tests using an in-process Router + Server + Client over real TCP, exercising every public client API (NewClient/Dial/DialTimeout, OpenPort/ClosePort, Read/ReadByHandle/ReadByName/ReadTyped, Write/WriteByHandle/WriteByName/WriteValue, GetState/SetState, ReadDeviceInfo, GetHandle/ReleaseHandle/ListSymbols/SymbolInfo) and verifying the server's symbol-table state; target >90% coverage of client/ and integration/client.
- [ ] Symbol parity completion: serve index groups 0xF007 (symbol info by name — response: DataType u32 + Size u32), 0xF008 (symbol version — response: single u32), and 0xF00A (symbol download — request: blob of AdsSymbolEntry structs, same format as the 0xF00B upload) in server/handler.go; tests in server/handler_test.go. Detailed wire formats: GO-PORT-ANALYSIS.md §15 (on the client-notifications branch, PR #2).
- [ ] CLI polish: cmd/adsrouter, cmd/adsserver, cmd/adsclient flags (--netid, --listen, --route, --name, --value, …) and clean error output (roadmap.md, Milestone 4 — CLI polish).

## Done

- [x] Review the comments I have recently modified, identify the suggested improvements, and implement the necessary changes. Test the changes and commit and push the completed work. — result: implemented the inline-comment suggestions: router.NewRouter(configPath) now loads the JSON config + routes internally (SeedRoutes → LoadRoutes; new ListenAddr/RouteCount accessors; cmd/adsrouter simplified to NewRouter → signal→Stop → Run with a "press Ctrl+C to stop" hint; the broken comment that kept origin/main from building is fixed), and server gained AddSymbol/Symbols() (used by adsserver's sample table). Full suite green under -race; live TCP smoke test passed.
- [x] Implement the user's code notes: client.NewClient() + simplified cmd/adsclient; server.AddReadOnlySymbol + cpp interop test — result: client.NewClient() dials the localhost router (127.0.0.1:48898) with the 5s default timeout; cmd/adsclient drops -gateway/-timeout (router is always localhost); server gained AddReadOnlySymbol (writable=false, write attempts get ADSERR_DEVICE_ACCESS_DENIED) and the C++ interop test now uses AddSymbol/AddReadOnlySymbol directly. Suite green under -race.
- [x] Create a README.md in the root folder — result: root README.md with project intro, package layout table, quickstart (router + demo server + client commands), sample symbol table, router JSON config example, library usage snippet, server feature list (services + index groups + notifications), documentation pointers, and dev commands.
