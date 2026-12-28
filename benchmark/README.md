# ADS Benchmark Harness — Go vs C++ AdsLib vs C# full stack

Benchmarks the Go ADS stack against the vendored C++ AdsLib reference and a
C# full-stack baseline: full command set × payload size (1 B–1 MiB) × client
concurrency (1–64). Opt-in — no benchmark runs in the default `go test ./...`
gate.

## Results

Run **2026-12-28e** — 387 cells (136 go + 140 cxx + 111 cs), zero go/cxx
errors. Two comparisons, two topologies:

| Comparison | What it measures | Result |
|---|---|---|
| **Go vs C++ AdsLib** | client-vs-client — both driven through one shared Go router + server | **Go 1.41× faster** (geomean, 136 cells) |
| **Go vs C# full stack** | stack-vs-stack — each stack brings its own router + server | **Go 3.2–20.2× faster** per command |

### Go vs C++ AdsLib

| Workload | Go vs C++ |
|---|---|
| Small payloads (1 B–1 KiB) | **1.72× geomean, up to 2.7×** |
| Fixed commands (state, deviceinfo, syminfo, list, …) | **1.65–1.91×** (per-command geomeans) |
| Large payloads (64 KiB–1 MiB) | **0.92× — the gap** (worst cell 0.66×: read_name 1 MiB, conc 64) |
| Notification push rate | parity (0.96×) |

Throughput ratio per workload (Go ÷ C++, geomean per group; green = Go faster,
red = C++ faster, dashed line = even):

![Go versus C++ AdsLib throughput ratio per workload - green bars are workloads where the Go client is faster, red bars where C++ is faster](results/parity.svg)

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
| deviceinfo | 15.7k ops/s | 82.8k ops/s | 5.3× |
| state | 19.5k | 85.8k | 4.4× |
| hnd_by_name | 18.7k | 85.4k | 4.6× |
| notify | 4.58k | 28.5k | 6.2× |
| notify_push | 800 pushes/s | 7.46k | 9.3× |
| read_hnd | 7.75k | 26.1k | 3.4× |
| read_name | 1.26k | 25.5k | 20.2× |
| write_hnd | 11.9k | 37.5k | 3.2× |
| write_name | 4.82k | 53.5k | 11.1× |
| rw_hnd | 13.9k | 45.7k | 3.3× |

![Go versus C# full-stack throughput ratio per command - green bars are commands where the Go stack is faster](results/go_vs_cs.svg)

The vendor stack runs 3–6× behind on ordinary commands and 11–20× behind on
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

- Run-to-run swing is ±0.15 on the large cells; re-measure before declaring a
  regression.
- These runs sit under a 4-core thermal cap (`GOMAXPROCS=4`) that flattens the
  Go side's conc=64 cells while the cap-immune C++ client stays flat — a
  fairness caveat, not a regression. Both clients share the one Go router, so
  router-side changes move both sides.

## Running

```bash
./benchmark/run.sh           # full run: 250 ms warmup + 1 s measured per cell
./benchmark/run.sh -quick    # smoke run: 50 ms warmup + 200 ms measured
./benchmark/run.sh -go-only  # skip the C++ client side
./benchmark/run.sh -cs-only  # run only the C# full-stack baseline
./benchmark/run.sh -no-cs    # skip the C# full-stack side
```

Driver flags pass through: `-out <path>` (merged CSV, default
`results/latest.csv`) and `-maxconc <n>` (cap concurrency levels). The C++
side needs `integration/server/build/AdsLib/libAdsLib.a` — one-time
`./integration/server/cxx/build.sh` (requires cmake); without it `run.sh`
warns and falls back to `-go-only`. The C# side needs the .NET 8 SDK; without
`dotnet` on PATH `run.sh` warns and falls back to `-no-cs`. The harness builds
on demand via `benchmark/cs/build.sh` (offline after the first NuGet restore).

## Harness

- **Fixture**: one shared symbol table + one Go server (AMS port 851) under
  router NetId `192.168.100.10.1.1`. Symbols are `BENCH.size*` BIGTYPEs
  (1 B … 1 MiB) plus `BENCH.i32`; both clients walk the identical command
  sequence — see `sweep_ops.go` (Go) and `cxx/bench_client.cpp` (C++).
- **Wire parity**: the public C API can't express name-tail READs
  (0xF004/0xF009), so the C++ client hand-builds `AmsRequest` frames
  byte-for-byte; the Go client matches via its public API + `ReadSymbol`.
  One router per worker mirrors AdsLib's one-in-flight-request-per-port model.
- **Measurement**: closed-loop workers, each with its own connection;
  warmup discarded; `ops/s = total ops / window`; nearest-rank percentiles
  over merged per-op latencies; `-race` off.
- **Results**: dated CSVs in `results/` (latest run: 387 rows = 136 go +
  140 cxx + 111 cs cells, columns
  `client,command,size,concurrency,ops_per_sec,p50_us,p99_us,errors`).
  The pristine C++ harness still measures `control` (the Go sweep has no
  counterpart); every graph and parity number excludes it, as they always
  have.

## Microbenchmarks

In-process `testing.B` benchmarks (build tag `benchmark`): frame
encode/decode, symbol lookups, server handler paths, and full
router-dispatch round trips including large-payload read/write. Run with
`go test -tags benchmark ./benchmark/` (16 benchmarks).