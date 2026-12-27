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
| `control` | WRITE_CONTROL (RUN) |
| `hnd_by_name` | READ_WRITE 0xF003 (name → handle) |
| `syminfo` | READ 0xF009 with name tail (raw, no cache) |
| `list` | READ 0xF00C `{count, blobSize}` + READ 0xF00B blob |
| `dtypes` | `list` + client-side DataType dedup |
| `download` | WRITE 0xF00A (idempotent, handles stay stable) |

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

280 rows (140 Go + 140 C++), zero errors. Go sustains ~88% of AdsLib C++ throughput (geomean over 140 cells; range 70–122%). Push rate matches within a few percent (notify_push geomean 97%).

**Full-run summary** (2026-12-27, post write-path fusion + TCP_NODELAY): the old systematic gap — 64 KiB–1 MiB writes at conc=64 (~67–76%) — lifted: worst large-write cell now 74%, write_hnd 1 MiB at 97%, most cells ≥80%. A controlled back-to-back comparison put the fusion at +12.9% geomean on large-write cells (17/18 up). Remaining weak spot: small-payload ops at conc=1 (~70–73% — fixed per-request cost, not payload copy). Go leads on large single-client reads (up to 122% at conc=1).

### Size-swept throughput (Go % of C++ at conc=64)

| Size | read_hnd | read_name | write_hnd | write_name | rw_hnd |
|---|---|---|---|---|---|
| 1 B | 94% | 99% | 99% | 101% | 100% |
| 64 B | 96% | 101% | 100% | 97% | 100% |
| 1 KiB | 96% | 104% | 90% | 89% | 96% |
| 64 KiB | 85% | 83% | 82% | 80% | 84% |
| 1 MiB | 93% | 90% | 97% | 78% | 74% |

Fixed-size commands at conc=64: control 99%, deviceinfo 92%, download 94%, dtypes 99%, hnd_by_name 101%, list 98%, notify 95%, notify_push 95%, state 98%, syminfo 100%.

Roadmap improvement points tracked in `benchmark/README.md` under "Roadmap Improvement Points".

## Microbenchmarks

In-process `testing.B` microbenchmarks (build tag `benchmark`): frame encode/decode, symbol name/handle/info/upload lookups, handler read/read-write/read-state paths, full router-dispatch round trip. 10 benchmarks, opt-in via `go test -tags benchmark`.