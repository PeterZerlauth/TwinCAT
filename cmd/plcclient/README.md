# `plcclient` — manual ADS client for a live PLC

A small command-line tool for poking at a **real** TwinCAT system by hand:
read and write symbols, check the PLC state, list the symbol table, and watch
values change — all over ADS, through your existing TwinCAT router.

It is client-only: the TwinCAT router and the PLC must already be running
(this repo's [router](../../router/README.md) is *not* involved). Think of it
as a lightweight stand-in for Beckhoff's `adstool` CLI — the external client
the [integration harness](../../integration/README.md) drives — for when you
just want to verify one symbol or sanity-check a connection.

## Requirements

- A machine that can reach the TwinCAT router (TCP :48898) — typically the
  Windows engineering PC itself.
- The PLC running with the test symbols below imported (or any symbols you
  like — pass them with `-symbol`).
- Go, to build. (The binary is pure Go; nothing Beckhoff-side is needed.)

## Build and run

`run.sh` builds the binary into this folder (gitignored) and passes every
argument through:

```bash
./cmd/plcclient/run.sh state                    # PLC state — the "is it up?" check
./cmd/plcclient/run.sh -symbol MAIN.x read      # typed read
./cmd/plcclient/run.sh -symbol MAIN.x write 42  # typed write
./cmd/plcclient/run.sh -netid 192.168.1.10.1.1 state   # a PLC on another machine
```

Or build and run directly:

```bash
go build -o plcclient ./cmd/plcclient/
./plcclient list
```

With no arguments the tool prints its full usage.

## Flags

Flags may appear **before or after** the command word — `plcclient watch
-for 5s` works the same as `plcclient -for 5s watch`.

| Flag | Default | Meaning |
|---|---|---|
| `-netid` | `127.0.0.1.1.1` | The PLC's AMS NetId (six-dot decimal). The word `localhost` (any case) is an alias for the local machine. |
| `-router` | `127.0.0.1:48898` | TCP address of the TwinCAT router. |
| `-port` | `851` | Target AMS port. `851` is the TwinCAT 3 PLC runtime; a TwinCAT 2 runtime uses `801`. |
| `-symbol` | `MAIN.byByte` | Symbol to operate on. |
| `-cycle` | `200ms` | Poll interval for `watch`, notification cycle for `notify`. |
| `-for` | run until Ctrl-C | Stop after this long. |

## Commands

| Command | What it does |
|---|---|
| `state` | ADS state + device state of the target (the quickest "is the PLC running?" check). |
| `deviceinfo` | Device identity: name, version, revision, build. |
| `info` | Type, size, and handle of `-symbol`. |
| `list` | The PLC's whole symbol table. |
| `read` | Typed read of `-symbol` — the value comes back decoded (bool/int/float/string). |
| `write <value>` | Typed write. Accepts `true`/`false`, integers, floats, quoted strings, or `0x…` hex bytes. |
| `watch` | Poll-read `-symbol` on the `-cycle` interval — a live value monitor. |
| `notify` | Subscribe to cycle notifications and print samples as they arrive. |

## Test symbols

The integration suite ([`integration/realtc`](../../integration/README.md))
and the manual checks expect a small set of writable symbols on the PLC:

- [`realtc_test_symbols.st`](realtc_test_symbols.st) — the declarations in
  Structured Text, for hand-typing into a PLC project.
- [`plc/`](plc/) — the same objects as importable TwinCAT XML files
  (`.TcPOU`/`.TcDUT`, one per POU/DUT), with an import-order README.

## Troubleshooting

- **`dial router: …`** — nothing is listening on the router address; check
  TwinCAT's router (system tray icon → *TwinCAT System Service*) or fix
  `-router`.
- **`connect …: connection refused` / AMS errors** — the NetId or port is
  wrong. `state` against the PLC runtime is the fastest way to confirm the
  pair; remember TC2 runtimes live on port `801`.
- **`symbol not found`** — the symbol name must match the PLC project exactly
  (`MAIN.byByte`, not `byByte`); `list` shows what the PLC actually exposes.
- Writes go straight to the running PLC — keep it out of any safety-relevant
  mode while experimenting.

---

*Part of [TwinCAT / ADS in Go](../../README.md) · © Peter Zerlauth · GPL-3.0 — see [LICENSE](../../LICENSE) · [CHANGELOG](../../CHANGELOG.md)*
