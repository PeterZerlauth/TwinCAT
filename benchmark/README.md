# ADS Benchmark Harness — Go vs C++ AdsLib vs C# Full Stack

Head-to-head throughput of the Go ADS stack against Beckhoff's C++ AdsLib
and a C# full-stack baseline, across the full ADS command set.

## Description

Benchmarks the Go ADS stack (`client/` + `router/` + `server/`) against two
reference stacks over the full command set × payload size (1 B–1 MiB) ×
client concurrency (1–64):

- **C++ AdsLib** — the vendored Beckhoff reference client (`third_party/ADS/`),
  driven through the same Go router + server as the Go client (client-vs-client).
- **C# full stack** — Beckhoff's own `AmsTcpIpRouter` + `AdsSymbolicServer` +
  `AdsClient` in one process (stack-vs-stack).

Opt-in: the sweep is a standalone driver (`run.sh`), and the in-process
microbenchmarks sit behind the `benchmark` build tag — nothing here runs in
the default `go test ./...` gate.

## Results

Run **2026-12-28g** — 387 cells (136 go + 140 cxx + 111 cs), zero go/cxx
errors (one transient C# cell carries 16 errors — see below):

| Comparison | What it measures | Result |
|---|---|---|
| **Go vs C++ AdsLib** | client-vs-client — both driven through one shared Go router + server | **Go 1.41× faster** (geomean, 136 cells) |
| **Go vs C# full stack** | stack-vs-stack — each stack brings its own router + server | **Go 3.0–21× faster** per command |

### Go vs C++ AdsLib

| Workload | Go vs C++ |
|---|---|
| Small payloads (1 B–1 KiB) | **1.70× geomean, up to 2.60×** |
| Fixed commands (state, deviceinfo, syminfo, list, …) | **1.51–1.77×** (per-command geomeans) |
| Large payloads (64 KiB–1 MiB) | **0.96× — the gap** (worst cell 0.76×: read_name 1 MiB, conc 4) |
| Notification push rate | parity (0.97×) |

Throughput ratio per Beckhoff basic command (Go ÷ C++, geomean per row — the
sweep's 14 commands aggregate into 8 basic commands; the sub-line under each
bar lists the per-command ratios; green = Go faster, red = C++ faster):

![Go versus C++ AdsLib throughput ratio per Beckhoff basic command - green bars are commands where the Go client is faster, red bars where C++ is faster](results/parity.svg)

Nine-run trend (2026-12-23 → 2026-12-28g; throughput panels + parity
geomean):

![Go vs C++ AdsLib throughput and parity geomean trend across nine benchmark runs](results/development.svg)

The four pre-2026-12-28 runs bracketed **0.88–0.92×** — Go was the slower
stack overall. Two server optimizations flipped it: copy-on-write values with
no-copy read views (`acb8d39`) and copying large values outside the table lock
(`e2cad61`). The five 2026-12-28 runs bracket **1.27 / 1.35 / 1.40 / 1.41 /
1.41**. The 12-28d run adds client/router frame-buffer reuse on the write path
(`b22a5ca`): pure-write large-payload parity (write_hnd/write_name, ≥ 64 KiB)
rose from 0.83× to 0.97× with no small-payload regression. That reuse is
router-side, so it lifted the C++ large-payload cells ~1.5× too — the
signature of shared frame allocation, not machine drift. The read-path
rework restores caller-buffer parity: the sweep uses the zero-alloc
`ReadByNameInto`/`ReadByHandleInto` variants with per-worker reused buffers
(AdsLib decodes into a reused caller buffer), and the server skips its second
name extraction when no hook is set — at the time of measurement the
large-payload group rose from 0.92× to 0.97× (worst cell 0.66× → 0.78×).
The 12-28g run completes the
Into family: `rw_hnd` now sweeps through `ReadWriteByHandleInto` (`70ddd43`).
The in-process A/B confirms the expected one-copy saving (−74 KB at 64 KiB,
−1.06 MB at 1 MiB per op), but the sweep-level large-payload group stays at
0.96× within the run swing — the remaining absolute ceiling (~4–5 payload
copies across client, router, and server) is shared by both clients, so it is
documented, not chased. The worst large cells are now read_name 1 MiB
(0.76–0.80×). The charts were reworked with 28g: `parity.svg` aggregates the
sweep's 14 commands into Beckhoff's 8 basic ADS commands — `syminfo`/`list`/
`dtypes`/`download` ride inside the Read/Write rows, `Write Control` is
C++-only and shows as a placeholder — and `development.svg`'s throughput
panels are linear from 0 with 5000-step gridlines; every value axis starts
at 0.0.

### Go vs C# full stack

The C# column is Beckhoff's own stack — `AmsTcpIpRouter` + `AdsSymbolicServer`
+ `AdsClient` running in one process (`benchmark/cs/`, NuGet
`Beckhoff.TwinCAT.Ads` 8.0.123). Unlike the Go/C++ pair, which share one Go
router + server, the C# side brings its own router and server, so this is
stack-vs-stack, not client-vs-client. The Go column runs the same shared
fixture the C++ column uses.

Measured per command (geomean over the error-free cells both sides measured):

| Command | C# full stack | Go stack | Go ÷ C# |
|---|---|---|---|
| deviceinfo | 15.8k ops/s | 85.0k ops/s | 5.4× |
| state | 20.8k | 82.9k | 4.0× |
| hnd_by_name | 19.3k | 81.4k | 4.2× |
| notify | 4.64k | 25.8k | 5.6× |
| notify_push | 800 pushes/s | 7.46k | 9.3× |
| read_hnd | 8.10k | 27.5k | 3.4× |
| read_name | 1.28k | 26.9k | 21.0× |
| write_hnd | 12.1k | 36.7k | 3.0× |
| write_name | 5.07k | 55.5k | 11.0× |
| rw_hnd | 13.9k | 46.4k | 3.3× |

![Go versus C# full-stack throughput ratio per command - green bars are commands where the Go stack is faster](results/go_vs_cs.svg)

The vendor stack runs 3.0–5.6× behind on ordinary commands and 11–21× behind
on name-based operations. Some cells are N/A or truncated for C#:

- `list` / `dtypes` / `download`: the C# server returns 0 bytes for the 0xF00C
  download index group, and the client has no symbol upload/download API.
- `syminfo`: the C# client caches symbol metadata and its `CleanupSymbolTable()`
  throws a NullReferenceException after the first `ReadSymbol`, so a per-op wire
  0xF009 re-resolution cannot be forced (a client bug, not a server limit).
- The C# server drops its router registration under sustained concurrent 1 MiB
  writes (conc ≥ 16 over long windows). The sweep detects the drop and stops
  gracefully, so `rw_hnd` and `write_name` carry no 1 MiB cells and `write_hnd`
  carries three of its four; in the 28g run the drop landed mid-cell, leaving
  one `write_hnd` 1 MiB cell (conc 16) with 16 transient errors — excluded from
  the table above. Reads, notifications, and all sub-1 MiB writes are captured.

### Measurement notes

- Run-to-run swing is ±0.15 on the large cells and occasionally larger on the
  C++ side (one run showed a +36% write_hnd 64 B conc 1 C++ spike, not a Go
  regression); re-measure before declaring a regression.
- These runs sit under a 4-core thermal cap (`GOMAXPROCS=4`) that flattens the
  Go side's conc=64 cells while the cap-immune C++ client stays flat — a
  fairness caveat, not a regression. Both clients share the one Go router, so
  router-side changes move both sides.
- The `notify_push` residual (0.97×) was investigated and closed: no library
  defect — ring-drop policy and state-lock contention were ruled out by
  measurement, and both clients are server-limited at the ~1 ms/notification
  floor. The residual is delivery-path handoff under the 4-core cap (Go drains
  through a channel, C++ counts in the dispatcher-thread callback) plus the
  server ticker's synchronous-write tick drops. Documented, not chased.
- The 28g C# baseline comes from a separate `-cs-only` re-run on the same
  machine (the in-sweep C# pass failed transiently); it runs its own router +
  server on loopback, so it does not touch the go/cxx fixture.

## What the harness measures

### Topology

```
Go client  ──┐
             ├──> Go router (192.168.100.10.1.1) ──> Go server (AMS port 851)
C++ client ──┘          client-vs-client

C# AdsClient ──> C# AmsTcpIpRouter (42.42.42.42.1.1) ──> C# BenchServer
                stack-vs-stack, all in one process (loopback 127.0.0.1:48900)
```

### Fixture

One shared symbol table + one Go server (`BENCHSERVER`, AMS port 851) under
router NetId `192.168.100.10.1.1`:

- `BENCH.size1` … `BENCH.size1048576` — BIGTYPE payload symbols
  (1 B, 64 B, 1 KiB, 64 KiB, 1 MiB)
- `BENCH.i32` — DINT notification target (initial value 7)

Write payloads are deterministic (`byte(i*7+13)` per position). The C# side
mirrors the `BENCH.size<N>` naming on its own server under its own router.

### Command reference

14 commands: 9 fixed (size 0), 5 payload-swept (every size × concurrency),
plus the push-rate probe. Wire ops are the Go client's; the C++ client builds
the identical frames by hand (see Wire parity).

| Command | Wire op | Go client API | go | cxx | cs |
|---|---|---|---|---|---|
| `deviceinfo` | `CmdReadDeviceInfo` | `ReadDeviceInfo` | ✓ | ✓ | ✓ |
| `state` | `CmdReadState` | `ReadState` | ✓ | ✓ | ✓ |
| `hnd_by_name` | READ_WRITE `0xF003` | `ReadWrite(IGrpSymHndByName, …)` | ✓ | ✓ | ✓ |
| `syminfo` | READ `0xF009` | `ReadSymbol` | ✓ | ✓ | n/a¹ |
| `list` | READ `0xF00C` + `0xF00B` | `Read` ×2 | ✓ | ✓ | n/a¹ |
| `dtypes` | `list` + client-side type dedup | — | ✓ | ✓ | n/a¹ |
| `download` | WRITE `0xF00A` | `Write` | ✓ | ✓ | n/a¹ |
| `notify` | ADD+DEL device notification (SERVERCYCLE, 10 ms) | `AddNotification` / `DeleteNotification` | ✓ | ✓ | ✓ |
| `notify_push` | server pushes at the 1 ms floor; workers drain | `AddNotification` + channel drain | ✓ | ✓ | ✓ |
| `read_hnd` | READ `0xF005` | `ReadByHandleInto` | ✓ | ✓ | ✓ |
| `write_hnd` | WRITE `0xF005` | `WriteByHandle` | ✓ | ✓ | ✓² |
| `rw_hnd` | READ_WRITE `0xF005` | `ReadWriteByHandleInto` | ✓ | ✓ | ✓² |
| `read_name` | READ `0xF004` (name tail) | `ReadByNameInto` | ✓ | ✓ | ✓ |
| `write_name` | WRITE `0xF004` (NUL name + payload) | `Write` | ✓ | ✓ | ✓² |

¹ C# client/server gaps — see Results.  ² truncated by the C#
router-registration drop under 1 MiB writes.

The pristine C++ harness also measures `control` (WRITE_CONTROL) — 4 cells the
Go sweep has no counterpart for; every graph and parity number excludes it,
as they always have.

### Wire parity

The public AdsLib C API can't express name-tail READs (`0xF004`/`0xF009`), so
the C++ client hand-builds `AmsRequest` frames byte-for-byte
(`cxx/bench_client.cpp`); the Go client matches via its public API +
`ReadSymbol`. Both walk the identical command sequence. One router per worker
mirrors AdsLib's one-in-flight-request-per-port model.

AdsLib decodes responses into a caller-supplied buffer that each worker
reuses across its window, so the Go sweep uses the zero-alloc
`ReadByNameInto`/`ReadByHandleInto`/`ReadWriteByHandleInto` variants with a
per-worker buffer — otherwise the Go side would pay a fresh 1 MiB
allocation + zeroing per op that the C++ side never pays, and the
comparison would measure allocator behavior instead of the wire path.

### Measurement methodology

- Closed-loop workers, each with its own connection.
- Warmup discarded; measured window 250 ms (full) or 50 ms + 200 ms (`-quick`).
- `ops/s = total ops / window`; nearest-rank p50/p99 over merged per-op
  latencies.
- `-race` off (it would distort throughput); the correctness gate is the
  separate `go test -race ./...` suite.

## Getting Started

### Dependencies

| Side | Needs |
|---|---|
| Go client (always) | Go toolchain |
| C++ AdsLib client | one-time `./integration/server/cxx/build.sh` (cmake + g++) producing `integration/server/build/AdsLib/libAdsLib.a`; `benchmark/cxx/build.sh` then compiles the client against it |
| C# full stack | .NET 8 SDK; `benchmark/cs/build.sh` restores the NuGet packages on first build (incremental and offline afterwards) |

### Installing

The harness runs from a repo checkout — there is nothing to install:

```bash
git clone https://github.com/PeterZerlauth/TwinCAT.git
cd TwinCAT
```

`run.sh` builds the driver (`benchmark/bench_driver`, gitignored) itself.

### Executing program

**The sweep** — full command set × payload sizes × concurrency:

```bash
./benchmark/run.sh            # full run: 250 ms warmup + 1 s measured per cell
./benchmark/run.sh -quick     # smoke run: 50 ms warmup + 200 ms measured
./benchmark/run.sh -go-only   # skip the C++ client side
./benchmark/run.sh -cxx-only  # skip the Go client side
./benchmark/run.sh -cs-only   # run only the C# full-stack baseline
./benchmark/run.sh -no-cs     # skip the C# full-stack side
```

`run.sh` builds the driver (`benchmark/bench_driver`, gitignored) and passes
every flag through to it. Driver flags: `-out <path>` (merged CSV, default
`results/latest.csv`) and `-maxconc <n>` (cap concurrency levels; e.g.
`-maxconc 16` drops the 64-worker level to cut CPU load). Missing
prerequisites degrade with a notice: no `libAdsLib.a` → runs `-go-only`; no
`dotnet` on PATH → runs `-no-cs`.

To rebuild and re-run just the C++ side, use `./benchmark/cxx/run.sh` (same
flags; results default to `results/cxx-only.csv`, gitignored, so the checked-in
`latest.csv` stays untouched).

**Microbenchmarks** — in-process `testing.B` benchmarks (build tag
`benchmark`), 17 in `micro_test.go`:

- Frame encode/decode (2)
- Symbol lookups: by name, by handle, info-by-name, upload blob (4)
- Server handler paths: read-by-handle, read-write, read-state (3)
- Router-dispatch round trips: read, read-into, read-write-into, read/write
  large payloads (6)
- Payload reads: fresh vs reused buffers (2)

```bash
go test -tags benchmark -bench . ./benchmark/
```

Plus `TestConcurrentWriteScaling` (`concurrent_test.go`): an in-process
throughput-vs-writer-count probe that indicts server table-lock contention.

```bash
go test -tags benchmark -run TestConcurrentWriteScaling -v ./benchmark
```

## Interpreting results

The driver prints a per-cell table and writes one merged CSV (default
`results/latest.csv`):

```
client,command,size,concurrency,ops_per_sec,p50_us,p99_us,errors
```

- `client`: `go` / `cxx` / `cs`; `size` 0 = fixed command, else payload bytes;
  `errors` counts failed ops inside the window.
- Dated runs (`results/2026-12-28g.csv`, …) are manual copies of `latest.csv`
  kept as the historical record — nine runs are checked in, from 2026-12-23.
- The three SVGs (`parity.svg`, `go_vs_cs.svg`, `development.svg`) are
  checked-in artifacts; the repo carries no chart generator.

### What this proves — and what it doesn't

**Proves:** client, router, and server throughput under one shared fixture, on
one machine, at the recorded runs.

**Doesn't prove:** behavior against a real TwinCAT PLC (that is
`integration/realtc`, build tag `realtc`, run against real hardware); latency
under race detection (the sweep runs `-race` off); or fairness of the C#
comparison beyond its documented topology (stack-vs-stack by design).

## Harness layout

| File | Role |
|---|---|
| `run.sh` | entry point: builds the driver, applies fallbacks, runs the sweep |
| `main.go` | driver: fixture, flags, cell loop, CSV merge, stdout table |
| `sweep.go` | sweep dimensions: sizes, concurrencies, command order, windows |
| `sweep_ops.go` | Go client op closures (one per command) + push probe |
| `sweep_report.go` | CSV fields, percentiles, deterministic payload |
| `doc.go` | package doc |
| `micro_test.go` | the 17 in-process benchmarks (tag `benchmark`) |
| `concurrent_test.go` | write-scaling probe (tag `benchmark`) |
| `cxx/bench_client.cpp` | AdsLib C++ client, hand-built frames |
| `cxx/build.sh` | compiles the C++ client against `libAdsLib.a` |
| `cxx/run.sh` | rebuilds the client and re-runs the C++-only sweep |
| `cs/Program.cs` | C# driver: stack start, cell loop |
| `cs/Sweep.cs` | measurement workers (ops + push) |
| `cs/BenchServer.cs` | C# symbol-server fixture |
| `cs/bench_cs.csproj` | NuGet refs (`Beckhoff.TwinCAT.Ads` 8.0.123) |
| `cs/build.sh` | `dotnet build` wrapper |
| `results/` | dated CSVs, `latest.csv`, three SVG charts |

## Adding a command

1. Register it in `sweep.go` — `commandOrder`, plus `fixedCommands` (size 0)
   or `sizeCommands` (swept over every size).
2. Add its op closure in `sweep_ops.go` (`goOpFactory`).
3. Mirror the wire sequence in `cxx/bench_client.cpp` (op function + dispatch
   chain) — hand-built frames where the public C API falls short.
4. Mirror it in `cs/Program.cs` (cell loop + `RunCell` case).
5. Re-run `./benchmark/run.sh` and refresh the charts with your own tooling.

## Further reading

- *Topology* above — why the harness shares one router + server across
  the Go/C++ clients and runs C# as a self-contained baseline.
- [ads/roadmap.md](../ads/roadmap.md) — protocol-package roadmap and
  resolved issues.

## Help

- **Numbers look off** — check *Measurement notes* and *What this proves —
  and what it doesn't* above; machine load and missing prerequisites are
  the usual suspects (missing sides degrade with a notice, see
  *Dependencies*).
- **Reproduce a checked-in run** — the dated CSVs in `results/` record the
  exact run; re-run with `./benchmark/run.sh` and compare cell by cell.
- **Stack overview** — the [root README](../README.md).

## Authors

- **Peter Zerlauth** — project owner and maintainer.

The implementation was written by an AI coding agent (OpenCode) working
under Peter's direction.

## Version History

Current pre-release: **v0.5.0-pre-release-2026-12-23** — this harness
landed with it (Phase 4). The Unreleased (2026-12-28) cycle added the
`Into`-family and reflection-symbol sweeps — full history in the
[root README](../README.md#version-history).

## License

GPL-3.0 — see [LICENSE](../LICENSE). The vendored C++ reference under
`third_party/ADS/` remains under its own MIT license (Beckhoff Automation
GmbH & Co. KG).

## Acknowledgments

- **Beckhoff Automation GmbH & Co. KG** — the ADS protocol and the C++
  AdsLib reference implementation ([third_party/ADS/](../third_party/ADS/)),
  used for wire-parity verification and benchmarks.
- README structure follows [DomPizzie's README template](https://gist.github.com/DomPizzie/7a5ff55ffa9081f2de27c315f5018afc).
