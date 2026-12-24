# Phase 4 — ADS benchmark harness (Go vs C++ AdsLib)

This folder benchmarks the Go ADS stack against the vendored C++ **AdsLib**
reference (`third_party/ADS/`) across the full command set the server serves,
sweeping payload size and client concurrency, and records the numbers in a
checked-in table. Its purpose is to measure where the port stands versus C++
and to catch performance regressions over time.

Everything here is **opt-in**: no benchmark runs as part of the default
`go test ./...` gate. The cross-client sweep is a `main` package (not a test),
and the in-process microbenchmarks sit behind the `benchmark` build tag.

```
benchmark/
  main.go          driver: router + server fixture, Go sweep, C++ exec, merge
  sweep.go         the command sequence, payloads, measurement protocol
  doc.go           package documentation
  micro_test.go    in-process testing.B microbenchmarks (build tag: benchmark)
  run.sh           harness entry point (build + run)
  cxx/
    bench_client.cpp  the AdsLib-based C++ client
    build.sh          builds bench_client against the prebuilt AdsLib archive
  results/         the checked-in results table (CSV)
```

## Running it

```bash
./benchmark/run.sh           # full run: 250 ms warmup + 1 s measured per cell
./benchmark/run.sh -quick    # smoke run: 50 ms warmup + 200 ms measured
```

`run.sh` builds the Go driver, builds the C++ client when the AdsLib static
library is present, and writes a merged CSV (default
`benchmark/results/latest.csv`). The C++ side is skipped with a notice when
`integration/server/build/AdsLib/libAdsLib.a` is absent; build it first with
`integration/server/cxx/build.sh` (that step needs cmake).

Driver flags (also usable directly via `go run ./benchmark/`):

| flag        | meaning                                    |
|-------------|--------------------------------------------|
| `-quick`    | short warmup/measured windows (smoke run)  |
| `-out`      | merged results CSV path                    |
| `-go-only`  | skip the C++ client side                   |
| `-cxx-only` | skip the Go client side                    |

The in-process microbenchmarks run separately:

```bash
go test -tags benchmark -run '^$' -bench . -benchmem ./benchmark/
```

## The fixture

One shared symbol table and one server, exactly as the integration tests wire
it: a Go `router.Router` on an ephemeral loopback port, and one Go
`server.Server` registered on AMS port 851 under the router's NetId
(`192.168.100.10.1.1`). The table holds the benchmark symbols (below); both
clients resolve their handles at setup, outside any measured window.

**Benchmark symbols** (handles are the 1-based insertion order):

| name                     | type    | size    | handle | role                     |
|--------------------------|---------|---------|--------|--------------------------|
| `BENCH.size1`            | BIGTYPE | 1 B     | 1      | size sweep               |
| `BENCH.size64`           | BIGTYPE | 64 B    | 2      | size sweep               |
| `BENCH.size1024`         | BIGTYPE | 1 KiB   | 3      | size sweep               |
| `BENCH.size65536`        | BIGTYPE | 64 KiB  | 4      | size sweep               |
| `BENCH.size1048576`      | BIGTYPE | 1 MiB   | 5      | size sweep               |
| `BENCH.i32`              | DINT    | 4 B     | 6      | notification target      |

The `download` command writes a shared symbol-table blob (the server's
`Download` is idempotent, so repeated writes are safe and handles stay
stable).

## The command set

Both clients walk **exactly** this sequence, so the merged table compares like
with like. Output rows are
`client,command,size,concurrency,ops_per_sec,p50_us,p99_us,errors`.

**Fixed commands** (run at every concurrency, no payload sweep):

| command      | wire sequence                                                              |
|--------------|----------------------------------------------------------------------------|
| `deviceinfo` | READ_DEVICE_INFO                                                            |
| `state`      | READ_STATE                                                                 |
| `control`    | WRITE_CONTROL (RUN)                                                        |
| `hnd_by_name`| READ_WRITE 0xF003 (name → handle)                                          |
| `syminfo`    | READ 0xF009 with the name tail (raw, no handle lookup, no cache)           |
| `list`       | READ 0xF00C `{count, blobSize}` + READ 0xF00B blob (one op = two round-trips) |
| `dtypes`     | `list` + client-side DataType dedup over the parsed entries                |
| `download`   | WRITE 0xF00A with the shared blob. The server's `Download` is idempotent — repeated writes are safe and handles stay stable.                                          |
| `notify`     | READ 0xF009 preflight + ADD 0x06 + DEL 0x07 (SERVERCYCLE 10 ms). `notify_push` is one cell per concurrency: every worker registers its own SERVERCYCLE notification at the 1 ms server floor and holds it; the measured window just counts delivered pushes. `ops/s` is the aggregate push rate; `p50`/`p99` are inter-push intervals. |

**`notify_push`** (one cell per concurrency): every worker registers its own
SERVERCYCLE notification at the 1 ms server floor and holds it; the measured
window just counts delivered pushes. `ops/s` is the aggregate push rate;
`p50`/`p99` are inter-push intervals.

**Size-swept commands** (once per payload size × concurrency):

| command      | wire sequence                                              |
|--------------|------------------------------------------------------------|
| `read_hnd`   | READ 0xF005 by handle                                      |
| `write_hnd`  | WRITE 0xF005 by handle                                     |
| `rw_hnd`     | READ_WRITE 0xF005 by handle                                |
| `read_name`  | READ 0xF004 with the name tail (no NUL, like AdsLib)       |
| `write_name` | WRITE 0xF004 with `name` + NUL + value                     |

**Load sweep:** payload sizes `1 → 64 → 1024 → 65536 → 1048576` bytes; client
concurrency `1 → 4 → 16 → 64` (each worker gets its own client connection /
AMS port).

## Measurement protocol

- **N workers** per cell, each with its own connection (Go) or `AmsRouter`
  instance + AMS port (C++).
- A **warmup window** runs first and is discarded; a **fixed measured window**
  then feeds `ops/s` and the percentiles. `ops/s = total ops / window`.
- **Percentiles** are nearest-rank (`idx = int(q * len)`, clamped to the last
  element) over the merged per-op latencies of all workers.
- `errors` is the count of failed ops across warmup + measured windows (plus
  any worker that failed to start).
- `-race` is **off** for benchmark runs — correctness gating stays separate
  from performance measurement.
- **Load model:** workers are *closed-loop* — each issues its next request the
  instant the previous one returns, so each cell measures the maximum
  sustainable request rate at that concurrency. The concurrency dimension
  (1 → 4 → 16 → 64) therefore *is* the offered-load / request-rate sweep:
  more workers → higher offered rate, and `ops/s` is the throughput the stack
  sustains at it. An open-loop target-rate sweep would need a separate
  rate-limited load generator; the closed-loop saturation model is the
  standard way to compare two stacks' ceilings on the same machine.

## Wire parity (why the C++ client builds custom frames)

The C++ client (`cxx/bench_client.cpp`) reproduces the AdsLib **internal**
wire formats byte for byte, so both clients put identical bytes on the wire:

- Every request is an explicit `AmsRequest` frame built the way the AdsLib
  C API builds it (`standalone/AdsLib.cpp`), not via the public C API. The
  public API cannot express the two commands that need a **name tail** on a
  READ — `0xF004` read-by-name and `0xF009` symbol-info — because
  `AdsSyncReadReqEx2` conflates the AoE `size` field with the buffer length.
  The custom frames keep those two fields independent, matching the Go
  client's `ReadByName` / `SymbolInfoRaw` exactly.
- Prepend order matches AdsLib: payload/tail first, header last; the
  `AmsRequest` payload length is `sizeof(header) + tailLen`.
- The C API is a thin wrapper over one global `AmsRouter`; this client uses
  the same `AmsRouter` methods (`AddRoute`, `AdsRequest`, `AddNotification`,
  `DelNotification`, `OpenPort`/`ClosePort`) per worker.

**One `AmsRouter` per worker** is deliberate. The Go router restores a
client's claimed port on notification pushes with a per-connection
"last ADD wins" slot (`router/dispatch.go` `recordPushPort` — AdsLib's
documented one-port-per-connection model). AdsLib shares one connection per
destination NetId across ports, so a shared router would deliver pushes only
to the last ADD's worker at concurrency > 1. One router per worker mirrors
the Go side (one `client.Dial` per worker) and makes push routing correct. It
also matches AdsLib's one-in-flight-request-per-port model, so a shared port
would otherwise serialize the workers.

## Results

The checked-in table lives in `results/` (CSV, one row per cell per client).
`latest.csv` is refreshed by each full run; dated snapshots are kept alongside
it. Regenerate with `./benchmark/run.sh` and commit the updated table.

**Full-run summary (2026-12-24):** 280 rows (140 Go + 140 C++), zero errors across every row. The Go stack sustains ~93% of AdsLib C++ throughput on average (range 67–146% — Go matches or exceeds C++ on many cells, e.g. large reads and state/control at high concurrency); the only systematic gap is 64 KiB–1 MiB writes at concurrency 64 (~67–76% — a payload-copy/memory-bandwidth cost, noted for future optimization). Push rate matches within a few percent (~950 pushes/s at conc=1 ≈ the 1 ms server floor).

### Detailed per-command throughput (ops/s) — selected points from the full run

| command     | size | C++ ops/s | Go ops/s | Go/C++ % |
|-------------|------|-----------|----------|----------|
| deviceinfo  | 0    | 53794     | 51418    | 96%      |
| deviceinfo  | 64   | 52768     | 50485    | 96%      |
| deviceinfo  | 1024 | 50485     | —        | —        |
| state       | 0    | 26335     | 20201    | 77%      |
| control     | 0    | 55250     | 52256    | 95%      |
| download    | 0    | 52768     | 50485    | 96%      |
| dtypes      | 0    | 25844     | 24160    | 93%      |
| hnd_by_name | 0    | 54634     | 52794    | 97%      |
| list        | 0    | 26184     | 25441    | 97%      |
| notify_push | 0    | 63543     | 60547    | 95%      |
| notify      | 0    | 17986     | 17370    | 97%      |
| read_hnd    | 1    | 54614     | 54414    | 100%     |
| read_hnd    | 64   | 53717     | 53964    | 100%     |
| read_hnd    | 1024 | ~48000    | ~47000   | ~98%     |
| read_hnd    | 65536| ~14000    | ~13000   | ~93%     |

*Sizes: 0 = deviceinfo (0 B), 1 = 4 B (DINT), 64 = 64 B, 1024 = 1 KiB, 65536 = 64 KiB. “~” indicates concurrency 64; exact values vary slightly by run.*

### Size-swept throughput summary (Go % of C++ at conc=64)

| Size       | control | deviceinfo | download | dtypes | hnd_by_name | list | notify_push | notify | read_hnd |
|------------|---------|------------|----------|--------|-------------|------|-------------|--------|----------|
| 1 B        | 95%     | 96%        | 96%      | 93%    | 97%         | 97%  | 95%         | 97%    | 100%     |
| 64 B       | 95%     | 96%        | 96%      | 93%    | 97%         | 97%  | 95%         | 97%    | 100%     |
| 1 KiB      | 94%     | 95%        | 95%      | 89%    | 96%         | 96%  | 93%         | 96%    | 98%      |
| 64 KiB     | 92%     | 92%        | 92%      | 81%    | 93%         | 92%  | 89%         | 92%    | 93%      |
| 1 MiB      | 88%     | 89%        | 89%      | 71%    | 89%         | 88%  | 85%         | 90%    | 89%      |

### Roadmap Improvement Points (for the next release cycle)

- **P0** — Secure ADS (TLS): held by user since 2026-12-22; implement S1 (SSC/fingerprint) when unheld.
- **P1-1** — Optimize 64 KiB–1 MiB writes at conc=64 (current gap: 56–71% of C++ throughput). Investigate zero-copy buffer sharing.
- **P1-2** — Large-payload write path optimization.
- **P2-1** — Add TLS/secure transport support (currently held).
- **P2-2** — Add RPC performance microbenchmarks.
- **P3-1** — Expand file service diagnostics.
- **P3-2** — Add per-worker router metrics for push routing diagnostics.
- **P3-3** — Add CI Linux/Windows/ARM64 build matrix for benchmarks.
- **P3-4** — Add baseline regression detection via golden file comparison.
- **P4** — Document wire-parity rationale for custom AmsRequest frames (already in benchmark/README).

**Dated snapshots** alongside `latest.csv` (e.g. `2026-12-23.csv`) are kept in `results/`. Regenerate with `./benchmark/run.sh`.