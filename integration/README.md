# Integration tests — the Go stack against real ADS clients

These tests prove wire-level compatibility by driving the Go router, server,
and client with **independent, non-Go ADS implementations**: Beckhoff's C++
[AdsLib](../third_party/ADS/) (the reference client library) and Beckhoff's
own `adstool` CLI. If a frame is wrong, a real Beckhoff client notices — that
is the point of the harness.

Everything here is **opt-in**: the C++ harnesses sit behind the `cxx` build
tag and the live-PLC suite behind `realtc`, so the default
`go test ./...` gate stays fast and dependency-free.

## Layout

| Directory | Tests | C++ far end |
|---|---|---|
| `client/` | Go client API against a C++ mock AMS server (`mock_server`) | plain g++, no AdsLib needed |
| `router/` | Go router driven by the original C++ AdsLib client, plus router↔router TLS (Secure ADS S1–S4) | AdsLib static lib + `client` binary |
| `server/` | Go server driven by AdsLib and by Beckhoff's `adstool` CLI | AdsLib static lib + `server_client` + `adstool` |
| `realtc/` | Go client against a **live TwinCAT PLC** (state, reads/writes, symbols, notifications, RPC, file service, process control) | none — real hardware |

## One-time C++ build

The `cxx` tests skip themselves when their binaries are missing, so building
is optional locally — but required to actually exercise the C++ clients (and
CI fails the run if they skip). Each directory is idempotent and skips its
cmake step when AdsLib is already built:

```bash
./integration/client/cxx/build.sh   # mock_server only (no AdsLib, no cmake)
./integration/router/cxx/build.sh   # AdsLib + mock_server + C++ client
./integration/server/cxx/build.sh   # AdsLib + server_client + adstool
```

Prerequisites: `cmake`, `g++` (or clang), and the vendored `third_party/ADS/`
clone (a git submodule). Outputs land in each directory's `build/` folder
(gitignored).

## Running

```bash
go test -tags cxx -race -count=1 ./integration/...   # C++ harnesses
go test -race -count=1 ./...                          # everything else (default gate)
```

## The live-PLC suite (`realtc`)

`integration/realtc/` runs the Go client against a real TwinCAT system —
typically from the Windows engineering PC that already hosts the router and
PLC. Nothing is mocked; the tests talk ADS over TCP :48898 like any client.

```bash
# minimal: read-only conformance (state, deviceinfo, reads, symbol info,
# notifications) — needs only the PLC's AMS NetId
REALTC_NETID=192.168.1.10.1.1 go test -tags realtc -v ./integration/realtc/
```

Every test skips itself unless its gate is set, so the suite is safe to run
against a shared PLC: start read-only, then opt into the invasive parts one
at a time.

### Environment

| Variable | Default | Purpose |
|---|---|---|
| `REALTC_NETID` | *(required)* | PLC AMS NetId — the gate for the whole suite. |
| `REALTC_ROUTER` | `127.0.0.1:48898` | Router TCP address. |
| `REALTC_PORT` | `851` | PLC AMS port (TC3 runtime; TC2 uses `801`). |
| `REALTC_SYMBOL` | `MAIN.byByte` | Default read/write target. |

Invasive gates — each unlocks the matching tests:

| Variable | Enables |
|---|---|
| `REALTC_ALLOW_WRITE=1` | Writes to the target symbol. |
| `REALTC_ALLOW_DOWNLOAD=1` | Client-side symbol download (0xF00A). |
| `REALTC_RPC=1` + `REALTC_RPC_METHOD=<name>` | RPC invocation (e.g. `NoOp`). |
| `REALTC_STRUCT=<name>` (+ `REALTC_STRUCT_FIELDS=<spec>`) | BIGTYPE struct reads, e.g. `Counter:3:4,Flag:33:1,Scale:4:4`. |
| `REALTC_ARRAY=<name>` (+ `REALTC_ARRAY_DT`, `REALTC_ARRAY_LEN`) | Array reads (defaults: DINT, length 4). |
| `REALTC_ALLOW_FILE=1` (+ `REALTC_FILE_PATH`, `REALTC_FILE_DIR`) | File service (defaults under `C:\TEMP`). |
| `REALTC_ALLOW_PROC=1` (+ `REALTC_NUMPROC`, `REALTC_PROC_CMDLINE`) | Process control — spawns real processes; use with care. |

### PLC-side prerequisites

The suite expects a small set of writable test symbols on the PLC
(`MAIN.byByte`, an array, a struct, an RPC function block). The declarations
live in [`realtc/plc/realtc_test_symbols.st`](realtc/plc/realtc_test_symbols.st);
importable TwinCAT XML versions of the same objects are under
[`cmd/plcclient/plc/`](../cmd/plcclient/plc/).

## Why skip guards matter

CI runs the `cxx` job with a skip guard: if a C++ harness test *skips*
because its binary is missing, the job fails and annotates every skip. A
green suite here means the C++ clients really ran — not that they quietly
went nowhere.

---

*Part of [TwinCAT / ADS in Go](../README.md) · © Peter Zerlauth · GPL-3.0 — see [LICENSE](../LICENSE) · [CHANGELOG](../CHANGELOG.md)*
