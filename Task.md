# Task.md

Task backlog for the OpenCode watcher (runs hourly, steers the TwinCAT session).
Add work as unchecked checkboxes under **Open** — the watcher picks up the topmost
one, implements it, tests it, commits and pushes, then checks it off with a one-line
result note.

Format (kept inside this comment so the watcher ignores it):
<!-- - [ ] describe a task here -->

## Open

- [ ] Open a pull request every hour. If the user has left comments in the code with things to do, start fixing and implementing those points.

## Done

- [x] Review the comments I have recently modified, identify the suggested improvements, and implement the necessary changes. Test the changes and commit and push the completed work. — result: implemented the inline-comment suggestions: router.NewRouter(configPath) now loads the JSON config + routes internally (SeedRoutes → LoadRoutes; new ListenAddr/RouteCount accessors; cmd/adsrouter simplified to NewRouter → signal→Stop → Run with a "press Ctrl+C to stop" hint; the broken comment that kept origin/main from building is fixed), and server gained AddSymbol/Symbols() (used by adsserver's sample table). Full suite green under -race; live TCP smoke test passed.
- [x] example finished task — result: one-line note of what happened (delete this line)
