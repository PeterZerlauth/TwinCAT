# ADS Benchmark Harness (Go vs C++ AdsLib)

Benchmarks the Go ADS stack against the vendored C++ AdsLib reference:
full command set × payload size (1 B–1 MiB) × client concurrency (1–64).
Opt-in — no benchmark runs in the default `go test ./...` gate.

## Which is faster?

**The Go client — 1.40× the C++ AdsLib throughput overall** (geomean over
136 cells, 2026-12-28d run, zero errors):

| Workload | Go vs C++ |
|---|---|
| Small payloads (1 B–1 KiB) | **1.69× geomean, up to 2.7×** |
| Fixed commands (state, deviceinfo, syminfo, list, …) | **1.7–2.0×** (per-command geomeans) |
| Large payloads (64 KiB–1 MiB) | **0.89× — the gap** (worst cell 0.69×: 64 KiB reads, conc 4) |
| Notification push rate | parity (0.97×) |

Throughput ratio per workload (Go ÷ C++, geomean per group; green = Go
faster, red = C++ faster, dashed line = even):

![Go versus C++ AdsLib throughput ratio per workload - green bars are workloads where the Go client is faster, red bars where C++ is faster](results/parity.svg)

Eight-run trend (throughput panels + parity geomean):

![Go vs C++ AdsLib throughput and parity geomean trend across eight benchmark runs](results/development.svg)

**Noise and history**: run-to-run swing is ±0.15 on the large cells; the
four 2026-12-28 runs bracketed the geomean at 1.27 / 1.40 / 1.35 / 1.40.
Those runs sit under a 4-core thermal cap (`GOMAXPROCS=4`) that flattens
the Go side's conc=64 cells while the cap-immune C++ client stays flat —
a fairness caveat, not a regression. Before 2026-12-28 the geomean was
0.88 (Go slower overall); the server optimizations (copy-on-write values,
copy-outside-lock large values, fused handle writes) flipped it. The
12-28d run adds the client/router frame-buffer reuse on the write path:
large-payload write parity rose from 0.83× to 0.97× (geomean), with no
small-payload regression. Both clients share this one Go router, so
router-side changes move both sides: the same frame-buffer reuse lifted
the C++ large-payload cells ~1.5× too (64 KiB/1 MiB up, small/fixed flat)
— the signature of per-frame allocation reuse, not machine drift.

## Running

```bash
./benchmark/run.sh           # full run: 250 ms warmup + 1 s measured per cell
./benchmark/run.sh -quick    # smoke run: 50 ms warmup + 200 ms measured
./benchmark/run.sh -go-only  # skip the C++ client side
```

Driver flags pass through: `-out <path>` (merged CSV, default
`results/latest.csv`) and `-maxconc <n>` (cap concurrency levels). The C++
side needs `integration/server/build/AdsLib/libAdsLib.a` — one-time
`./integration/server/cxx/build.sh` (requires cmake); without it `run.sh`
warns and falls back to `-go-only`.

## Harness

- **Fixture**: one shared symbol table + one Go server (AMS port 851) under
  router NetId `192.168.100.10.1.1`. Symbols are `BENCH.size*` BIGTYPEs
  (1 B … 1 MiB) plus `BENCH.i32`; both clients walk the identical command
  sequence — see `sweep_ops.go` (Go) and `cxx/bench_client.cpp` (C++).
- **Wire parity**: the public C API can't express name-tail READs
  (0xF004/0xF009), so the C++ client hand-builds `AmsRequest` frames
  byte-for-byte; the Go client matches via its public API + `SymbolInfo`.
  One router per worker mirrors AdsLib's one-in-flight-request-per-port model.
- **Measurement**: closed-loop workers, each with its own connection;
  warmup discarded; `ops/s = total ops / window`; nearest-rank percentiles
  over merged per-op latencies; `-race` off.
- **Results**: dated CSVs in `results/` (272 rows = 136 cells × 2 clients,
  columns `client,command,size,concurrency,ops_per_sec,p50_us,p99_us,errors`).
  `control` was dropped 2026-12-28 and is excluded from the graph.

## Microbenchmarks

In-process `testing.B` benchmarks (build tag `benchmark`): frame
encode/decode, symbol lookups, server handler paths, and full
router-dispatch round trips including large-payload read/write. Run with
`go test -tags benchmark ./benchmark/` (15 benchmarks).