# TwinCAT ADS Go Stack

A Go implementation of Beckhoff ADS protocol with full C++ AdsLib server parity.

## Quick Start

```bash
go run ./cmd/adsserver    # start server + router
go run ./cmd/adsclient -h # show CLI help
cd benchmark && ./run.sh  # opt-in benchmark harness
go test -race -count=1 ./... # run test suite
```

## Packages

| Package | Purpose |
|---|---|
| `ads/` | Wire-format encoding/decoding, RPC, symbols, arrays, structs |
| `client/` | Go ADS client (C1–C7 roadmap; target-bound Connect, dst-free ops) |
| `cmd/adsserver/` | Server start/stop with sample table |
| `cmd/adsclient/` | CLI driving full command sequence |
| `cmd/adsrouter/` | Router configuration and control |
| `integration/` | E2E tests (C++ AdsLib client through Go router) |
| `router/` | AMS router (one per PC, port :48898) |
| `server/` | Go ADS server (in-memory symbol table) |
| `third_party/ADS/` | Vendored C++ AdsLib client reference |

## Status (2026-12-24)

- **Phase 1–6**: complete (ADS protocol, symbol table, notifications, RPC + rich types, benchmarks)
- **Phase 2 (notifications)**: complete — ADD/DEL + push throughput across concurrency
- **Phase 3 (RPC + rich types)**: complete — RegisterRpc2, InvokeRpcMethod, symbol attributes
- **Phase 4 (benchmarks)**: complete — 280 rows, zero errors; Go sustains ~90–104% of AdsLib C++
- **Secure ADS (TLS)**: HELD by user (S1 on hold; see SECURE_ADS_SPEC.md)

**All gates green**: gofmt, go vet, staticcheck, go test -race -count=1 ./...

## Next Steps

- **Secure ADS (TLS)**: unhold per user decision when ready
- **Benchmark regression detection**: regenerate with `./benchmark/run.sh` and commit `results/latest.csv`