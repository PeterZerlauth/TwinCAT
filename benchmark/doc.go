// Command benchmark is the phase-4 performance harness for the Go ADS stack.
// It profiles the Go client and the vendored C++ AdsLib client side-by-side
// under identical conditions, producing a merged CSV of ops/s and percentiles.
//
// **What it does**: starts one Go router and one Go server loaded with a fixed
// benchmark symbol table, then drives both clients through the same command
// sequence and payload sweep, merging results into `benchmark/results/latest.csv`.
// The C++ client (`cxx/bench_client.cpp`) builds custom `AmsRequest` frames
// byte-for-byte (the public C API cannot express the name-tail READs 0xF004/0xF009);
// the Go client uses the public AdsLib API + `SymbolInfoRaw` (raw 0xF009).
//
// **Design rationale** (see benchmark/README.md):
//   - One `AmsRouter` per worker (mirrors one `client.Dial` per worker) for correct
//     push routing — confirmed by push-throughput matching within a few percent.
//   - Wire parity is exact: C++ custom frames vs. Go public API + `SymbolInfoRaw`.
//   - Closed-loop saturation model: workers issue the next request immediately, so
//     concurrency IS the request-rate sweep.
//   - Microbenchmarks (frame encode/decode, symbol lookups, handler paths, router
//     dispatch round-trip) live in `micro_test.go` behind `//go:build benchmark`.
//
// The sweep is opt-in and never part of the default `go test ./...` gate:
//
//	go run ./benchmark            # full sweep (needs benchmark/cxx built)
//	go run ./benchmark -quick     # short windows, smoke run
//	go run ./benchmark -go-only   # Go client side only
//
// The in-process microbenchmarks live in `micro_test.go` behind the
// `//go:build` benchmark tag: go test -tags benchmark ./benchmark.
//
// See benchmark/README.md for the command set, wire-parity rules, load-model
// interpretation, and the full-run results table.
package main
