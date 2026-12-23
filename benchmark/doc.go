// Command benchmark is the phase-4 performance harness: it starts one Go
// router and one Go server loaded with a fixed benchmark symbol table, then
// drives both clients — the Go client package and the AdsLib-based C++
// client in cxx/ — through the same command sequence over the same
// loopback router, and merges their results into one table.
//
// The sweep is opt-in and never part of the default `go test ./...` gate:
//
//	go run ./benchmark            # full sweep (needs benchmark/cxx built)
//	go run ./benchmark -quick     # short windows, smoke run
//	go run ./benchmark -go-only   # Go client side only
//
// The in-process microbenchmarks (frame codec, symbol codec, symbol table,
// payload codec, loopback dispatch) live in micro_test.go behind the
// "benchmark" build tag: go test -tags benchmark ./benchmark.
//
// See README.md for the command set, the wire-parity rules both clients
// follow, and the known asymmetries.
package main
