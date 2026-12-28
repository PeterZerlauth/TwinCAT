# Phase 4 — ADS Benchmark Harness (Go vs C++ AdsLib)

Benchmarks the Go ADS stack against the vendored C++ AdsLib reference across the full command set, sweeping payload size and client concurrency. Results are recorded in a checked-in table for regression detection.

**Opt-in**: no benchmark runs in the default `go test ./...` gate.

## Running

```bash
./benchmark/run.sh           # full run: 250 ms warmup + 1 s measured per cell
./benchmark/run.sh -quick    # smoke run: 50 ms warmup + 200 ms measured
./benchmark/run.sh -go-only  # skip C++ client side
./benchmark/run.sh -cxx-only # skip Go client side
```

Extra driver flags pass through: `-out <path>` (merged CSV, default
`benchmark/results/latest.csv`) and `-maxconc <n>` (cap concurrency levels,
e.g. `16` drops the 64-worker cells). The C++ side needs the AdsLib archive
`integration/server/build/AdsLib/libAdsLib.a` — one-time
`./integration/server/cxx/build.sh` (requires cmake). Without it `run.sh`
warns and falls back to `-go-only`.

## Fixture

One shared symbol table + one Go server on AMS port 851 under router NetId `192.168.100.10.1.1`.

**Symbols** (handles are 1-based insertion order):

| name | type | size | handle | role |
|---|---|---|---|---|
| `BENCH.size1` | BIGTYPE | 1 B | 1 | size sweep |
| `BENCH.size64` | BIGTYPE | 64 B | 2 | size sweep |
| `BENCH.size1024` | BIGTYPE | 1 KiB | 3 | size sweep |
| `BENCH.size65536` | BIGTYPE | 64 KiB | 4 | size sweep |
| `BENCH.size1048576` | BIGTYPE | 1 MiB | 5 | size sweep |
| `BENCH.i32` | DINT | 4 B | 6 | notification target |

## Commands

Both clients walk this exact sequence for comparable results. Output:
`client,command,size,concurrency,ops_per_sec,p50_us,p99_us,errors`

### Fixed commands (every concurrency, no payload sweep)

| command | wire sequence |
|---|---|
| `deviceinfo` | READ_DEVICE_INFO |
| `state` | READ_STATE |
| `hnd_by_name` | READ_WRITE 0xF003 (name → handle) |
| `syminfo` | READ 0xF009 with name tail (raw, no cache) |
| `list` | READ 0xF00C `{count, blobSize}` + READ 0xF00B blob |
| `dtypes` | `list` + client-side DataType dedup |
| `download` | WRITE 0xF00A (idempotent, handles stay stable) |

`control` (WRITE_CONTROL RUN) was dropped on 2026-12-28 as redundant with
`state`; the dated 12-23…12-27b CSVs still carry its rows, and the
development graph excludes it from every column so the parity trend stays
comparable.

### Size-swept (once per size × concurrency)

| command | wire sequence |
|---|---|
| `read_hnd` | READ 0xF005 by handle |
| `write_hnd` | WRITE 0xF005 by handle |
| `rw_hnd` | READ_WRITE 0xF005 by handle |
| `read_name` | READ 0xF004 with name tail (no NUL) |
| `write_name` | WRITE 0xF004 with `name` + NUL + value |

### Load sweep

Payload sizes: `1 → 64 → 1024 → 65536 → 1048576` bytes
Concurrency: `1 → 4 → 16 → 64` (each worker gets its own connection/port).

### `notify_push` (one cell per concurrency)

Every worker registers its own SERVERCYCLE notification at the 1 ms server floor.
`ops/s` is the aggregate push rate; `p50`/`p99` are inter-push intervals.

## Measurement

- **Warmup window** discarded; **measured window** feeds `ops/s` and percentiles.
- `ops/s = total ops / window`
- **Percentiles**: nearest-rank over merged per-op latencies of all workers.
- `errors` = failed ops across warmup + measured windows.
- **Load model**: closed-loop — each worker issues next request immediately after previous returns. Concurrency dimension (1→4→16→64) is the offered load sweep.
- `-race` off for benchmark runs.

## Wire Parity

C++ client (`cxx/bench_client.cpp`) builds custom `AmsRequest` frames byte-for-byte (public C API can't express name-tail READs 0xF004/0xF009 — `AdsSyncReadReqEx2` conflates AoE size with buffer length). Go client uses public API + `SymbolInfoRaw` (raw 0xF009) to match.

**One AmsRouter per worker** is deliberate: Go router's per-connection "last ADD wins" push-port slot mirrors one `client.Dial` per worker, matching AdsLib's one-in-flight-request-per-port model.

## Results

272 rows (136 cells × 2 clients), zero errors. **Parity geomean 1.35**
(2026-12-28c, the post read-into-buffer re-run): Go leads AdsLib C++
overall — small payloads (1 B–1 KiB) run at ~1.9–2.7x, while large
(64 KiB–1 MiB) writes and read/writes remain the gap (0.83x geomean
over the 24 large write/rw cells; worst 0.67–0.69x: `write_hnd` and
`write_name` 1 MiB c4). `rw_hnd` 64 KiB has left the worst list (+9–27%
vs the 12-28b probe, consistent with the single-copy write path). Push
rate matches within a few percent (notify_push geomean 0.98).

**Environment caveat**: the 2026-12-28 runs are under the 4-core
thermal cap (`GOMAXPROCS=4`). The in-process Go sweep shares one
runtime, so its conc=64 cells run ~3x the pre-cap runs while the
GOMAXPROCS-immune C++ client stays flat. Three same-day runs bracket
the noise — 12-28: 1.27, 12-28b: 1.40, 12-28c: 1.35 — inside the
documented ±0.15 run-to-run swing of the large cells.

History: 2026-12-27 geomean 0.88. The shipped server work (copy-on-write
values, copy-outside-lock large values, fused handle writes) lifted the write
cells — in cap-controlled A/B probes, +41–67% at 64 B and +5–21% at 1 KiB —
while the overall flip to 1.27+ also carries the cap effect above. The trend
is charted below (seven runs):

![Go vs C++ AdsLib throughput and parity geomean trend across seven benchmark runs](results/development.svg)

### Size-swept throughput (Go % of C++ at conc=64)

| Size | read_hnd | read_name | write_hnd | write_name | rw_hnd |
|---|---|---|---|---|---|
| 1 B | 244% | 250% | 250% | 266% | 249% |
| 64 B | 251% | 257% | 247% | 244% | 247% |
| 1 KiB | 202% | 197% | 214% | 240% | 190% |
| 64 KiB | 89% | 95% | 85% | 89% | 81% |
| 1 MiB | 79% | 78% | 72% | 71% | 81% |

Fixed-size commands at conc=64: deviceinfo 247%, state 255%, hnd_by_name
252%, syminfo 239%, list 237%, dtypes 232%, download 225%, notify 236%,
notify_push 97%.

## Microbenchmarks

In-process `testing.B` microbenchmarks (build tag `benchmark`): frame encode/decode, symbol name/handle/info/upload lookups, handler read/read-write/read-state paths, full router-dispatch round trip. 10 benchmarks, opt-in via `go test -tags benchmark`.