# `plcclient` — manual ADS client for a live PLC

A small command-line tool for poking at a **real** TwinCAT system by hand:
read and write symbols, check the PLC state, and watch values change.

## Description

`plcclient` talks ADS through your existing TwinCAT router — it is
client-only, so the TwinCAT router and the PLC must already be running
(this repo's [router](../../router/README.md) is *not* involved). Think of
it as a lightweight stand-in for Beckhoff's `adstool` CLI — the external
client the [integration harness](../../integration/README.md) drives — for
when you just want to verify one symbol or sanity-check a connection.

## Getting Started

### Dependencies

- A machine that can reach the TwinCAT router (TCP :48898) — typically the
  Windows engineering PC itself.
- The PLC running with the test symbols below imported (or any symbols you
  like — pass them with `-symbol`).
- Go 1.27+, to build. (The binary is pure Go; nothing Beckhoff-side is
  needed.)

### Installing

From a repo checkout:

```bash
git clone https://github.com/PeterZerlauth/TwinCAT.git
cd TwinCAT
```

`run.ps1` (Windows PowerShell) fetches the ADS library with
`go get github.com/PeterZerlauth/TwinCAT@main`, runs the full test
suite against the PLC, and writes the report plus wire trace to
`output.md` next to the script.

### Executing program

```powershell
.\run.ps1
```

Then inspect `cmd/plcclient/output.md` — every check is logged as
`[PASS]`/`[FAIL]` with the raw ADS frames around it.

## What the suite covers

The run drives the full client API against `127.0.0.1.1.1:851` and logs
every check as `[PASS]`/`[FAIL]`:

1. Connect, ADS state, device state, device information.
2. Symbol listing; typed read of every symbol on the PLC.
3. Symbol info, typed read/write of `MAIN.byByte`.
4. Data-type query, array read/write of `MAIN.arrDint`.
5. Handle create/read/write/delete (0xF003/0xF005/0xF006).
6. Atomic ReadWrite on 0xF003 (name → handle) — the only atomic
   read-write TC3 serves for symbols; value RW on 0xF005 stays
   separate (Read + Write).
7. Name-based read/write (0xF004).
8. STRING/WSTRING round-trips of `MAIN.sText`/`MAIN.sWText`
   (typed API + generic `ReadValue`/`WriteValue`).
9. Struct read/write of `MAIN.stTest`.
10. RPC method calls on `MAIN.fbRpc`: `NoOp` (with an `nCalls`
    read-back proving it ran) and `Add(20, 22) == 42`.
11. Typed read/write of every remaining `MAIN` variable.
12. Cycle notifications: register, receive samples, delete.
13. WriteControl without changing the PLC state.

The Markdown summary lands in `result.md`; the console log and wire trace
in `output.md`.

## Test symbols

The integration suite ([`integration/realtc`](../../integration/README.md))
and the manual checks expect a small set of writable symbols on the PLC:

- [`realtc_test_symbols.st`](../../integration/realtc/plc/realtc_test_symbols.st) — the declarations in
  Structured Text, for hand-typing into a PLC project.
- [`plc/`](plc/) — the same objects as importable TwinCAT XML files
  (`.TcPOU`/`.TcDUT`, one per POU/DUT), with an import-order README.

## Help

- **`dial router: …`** — nothing is listening on the router address; check
  TwinCAT's router (system tray icon → *TwinCAT System Service*) or fix
  `-router`.
- **`connect …: connection refused` / AMS errors** — the NetId or port is
  wrong. `state` against the PLC runtime is the fastest way to confirm the
  pair; remember TC2 runtimes live on port `801`.
- **`symbol not found`** — the symbol name must match the PLC project
  exactly (`MAIN.byByte`, not `byByte`); `list` shows what the PLC actually
  exposes.
- Writes go straight to the running PLC — keep it out of any safety-relevant
  mode while experimenting.

## Authors

- **Peter Zerlauth** — project owner and maintainer.

The implementation was written by an AI coding agent (OpenCode) working
under Peter's direction.

## Version History

Added in the Unreleased (2026-12-28) cycle together with the importable
TwinCAT XML test symbols — full history in
[CHANGELOG.md](../../CHANGELOG.md).

## License

GPL-3.0 — see [LICENSE](../../LICENSE). The vendored C++ reference under
`third_party/ADS/` remains under its own MIT license (Beckhoff Automation
GmbH & Co. KG).

## Acknowledgments

- **Beckhoff Automation GmbH & Co. KG** — the ADS protocol and the C++
  AdsLib reference implementation ([third_party/ADS/](../../third_party/ADS/)),
  whose `adstool` CLI this tool loosely mimics.
- README structure follows [DomPizzie's README template](https://gist.github.com/DomPizzie/7a5ff55ffa9081f2de27c315f5018afc).