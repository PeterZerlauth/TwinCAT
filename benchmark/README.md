# ADS Benchmark Harness — Go vs C++ AdsLib vs C# Full Stack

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

Run **2026-12-28f** — 387 cells (136 go + 140 cxx + 111 cs), zero go/cxx
errors:

| Comparison | What it measures | Result |
|---|---|---|
| **Go vs C++ AdsLib** | client-vs-client — both driven through one shared Go router + server | **Go 1.42× faster** (geomean, 136 cells) |
| **Go vs C# full stack** | stack-vs-stack — each stack brings its own router + server | **Go 3.1–23.6× faster** per command |

### Go vs C++ AdsLib

| Workload | Go vs C++ |
|---|---|
| Small payloads (1 B–1 KiB) | **1.71× geomean, up to 2.65×** |
| Fixed commands (state, deviceinfo, syminfo, list, …) | **1.62–1.78×** (per-command geomeans) |
| Large payloads (64 KiB–1 MiB) | **0.97× — the gap** (worst cell 0.78×: rw_hnd 1 MiB, conc 4) |
| Notification push rate | parity (0.98×) |

Throughput ratio per workload (Go ÷ C++, geomean per group; green = Go faster,
red = C++ faster, dashed line = even):

![Go versus C++ AdsLib throughput ratio per workload - green bars are workloads where the Go client is faster, red bars where C++ is faster](results/parity.svg)

Ten-run trend (2026-12-23 → 2026-12-28f; throughput panels + parity geomean):

![Go vs C++ AdsLib throughput and parity geomean trend across ten benchmark runs](results/development.svg)

The four pre-2026-12-28 runs bracketed **0.88–0.92×** — Go was the slower
stack overall. Two server optimizations flipped it: copy-on-write values with
no-copy read views (`acb8d39`) and copying large values outside the table lock
(`e2cad61`). The six 2026-12-28 runs bracket **1.27 / 1.40 / 1.35 / 1.40 /
1.41 / 1.42**. The 12-28d run adds client/router frame-buffer reuse on the write path
(`b22a5ca`): pure-write large-payload parity (write_hnd/write_name, ≥ 64 KiB)
rose from 0.83× to 0.97× with no small-payload regression. That reuse is
router-side, so it lifted the C++ large-payload cells ~1.5× too — the
signature of shared frame allocation, not machine drift. The 12-28f run
restores caller-buffer parity on the read path: the sweep now uses the
zero-alloc `ReadByNameInto`/`ReadByHandleInto` variants with per-worker reused
buffers (AdsLib decodes into a reused caller buffer), and the server skips its
second name extraction when no hook is set. The large-payload group rises from
0.92× to 0.97× (worst cell 0.66× → 0.78×); rw_hnd is the remaining holdout —
it has no Into variant yet, so it still allocates the read-back buffer per op.

### Go vs C# full stack

The C# column is Beckhoff's own stack — `AmsTcpIpRouter` + `AdsSymbolicServer`
+ `AdsClient` running in one process (`benchmark/cs/`, NuGet
`Beckhoff.TwinCAT.Ads` 8.0.123). Unlike the Go/C++ pair, which share one Go
router + server, the C# side brings its own router and server, so this is
stack-vs-stack, not client-vs-client. The Go column runs the same shared
fixture the C++ column uses.

Measured per command (geomean over each command's measured cells):

| Command | C# full stack | Go stack | Go ÷ C# |
|---|---|---|---|
| deviceinfo | 14.7k ops/s | 86.0k ops/s | 5.8× |
| state | 21.1k | 82.7k | 3.9× |
| hnd_by_name | 19.7k | 82.5k | 4.2× |
| notify | 5.19k | 26.8k | 5.2× |
| notify_push | 800 pushes/s | 7.58k | 9.5× |
| read_hnd | 8.00k | 27.3k | 3.4× |
| read_name | 1.22k | 28.6k | 23.6× |
| write_hnd | 12.0k | 36.6k | 3.1× |
| write_name | 5.05k | 57.6k | 11.4× |
| rw_hnd | 13.8k | 48.1k | 3.5× |

![Go versus C# full-stack throughput ratio per command - green bars are commands where the Go stack is faster](results/go_vs_cs.svg)

The vendor stack runs 3–6× behind on ordinary commands and 11–24× behind on
name-based operations. Some cells are N/A or truncated for C#:

- `list` / `dtypes` / `download`: the C# server returns 0 bytes for the 0xF00C
  download index group, and the client has no symbol upload/download API.
- `syminfo`: the C# client caches symbol metadata and its `CleanupSymbolTable()`
  throws a NullReferenceException after the first `ReadSymbol`, so a per-op wire
  0xF009 re-resolution cannot be forced (a client bug, not a server limit).
- The C# server drops its router registration under sustained concurrent 1 MiB
  writes (conc ≥ 16 over long windows). The sweep detects the drop and stops
  gracefully, so `rw_hnd` and `write_name` carry no 1 MiB cells and `write_hnd`
  is missing one. Reads, notifications, and all sub-1 MiB writes are captured.

### Measurement notes

- Run-to-run swing is ±0.15 on the large cells and occasionally larger on the
  C++ side (the 12-28f write_hnd 64 B conc 1 cell is a +36% C++ spike, not a
  Go regression); re-measure before declaring a regression.
- These runs sit under a 4-core thermal cap (`GOMAXPROCS=4`) that flattens the
  Go side's conc=64 cells while the cap-immune C++ client stays flat — a
  fairness caveat, not a regression. Both clients share the one Go router, so
  router-side changes move both sides.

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

## Running

### Prerequisites

| Side | Needs |
|---|---|
| Go client (always) | Go toolchain |
| C++ AdsLib client | one-time `./integration/server/cxx/build.sh` (cmake + g++) producing `integration/server/build/AdsLib/libAdsLib.a`; `benchmark/cxx/build.sh` then compiles the client against it |
| C# full stack | .NET 8 SDK; `benchmark/cs/build.sh` restores the NuGet packages on first build (incremental and offline afterwards) |

### The sweep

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

### Microbenchmarks

In-process `testing.B` benchmarks (build tag `benchmark`), 16 in
`micro_test.go`:

- Frame encode/decode (2)
- Symbol lookups: by name, by handle, info-by-name, upload blob (4)
- Server handler paths: read-by-handle, read-write, read-state (3)
- Router-dispatch round trips: read, read-into, read/write large payloads (5)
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
- Dated runs (`results/2026-12-28f.csv`, …) are manual copies of `latest.csv`
  kept as the historical record — ten runs are checked in, from 2026-12-23.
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
| `micro_test.go` | the 16 in-process benchmarks (tag `benchmark`) |
| `concurrent_test.go` | write-scaling probe (tag `benchmark`) |
| `cxx/bench_client.cpp` | AdsLib C++ client, hand-built frames |
| `cxx/build.sh` | compiles the C++ client against `libAdsLib.a` |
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

- `deep_dive_cpp_vs_go.md` — the full C++ AdsLib vs Go comparison; §5 covers
  the benchmark topology rationale (shared router + server, C# baseline).
- `roadmap.md` — Phase 4 (benchmark) status and history.