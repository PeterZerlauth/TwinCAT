# TwinCAT ADS Go Stack — Pre-Release Documentation

**Repository**: github.com/PeterZerlauth/TwinCAT  
**Today**: 2026-12-23  
**Phase**: 4 (benchmarks) complete; Secure ADS (TLS) held by user

## Overview

A Go implementation of the Beckhoff ADS (Algebraic Device Specification) protocol,
targeting full C++ AdsLib server parity. The stack supports:

- **READ / WRITE / READ_WRITE / READ_STATE / WRITE_CONTROL / READ_DEVICE_INFO**
- **Symbol index groups** 0xF003–0xF00C, 0xF100
- **Device notifications** (ADD 0x06 / DEL 0x07 / push 0x08, SERVERCYCLE and
  SERVERONCHA modes)
- **Full symbol table** (arrays, structs, DINT, BIGTYPE, writable/readonly)

The vendored `ADS/` reference is client-only; this project provides the server
side with wire formats grounded in the vendored C++ reference and Beckhoff
documentation.

## Repository Structure

```
.
├── ads/                   # Wire-format encoding/decoding (header, frame, payload,
                           # symbol entries, RPC params, array/struct encode-decode)
├── benchmark/             # Go vs AdsLib C++ benchmark harness (opt-in, build tag)
│   ├── main.go          # driver: router + server fixture, sweep, C++ exec, merge
│   ├── sweep.go         # command sequence, payloads, measurement protocol
│   ├── micro_test.go    # 10 testing.B microbenchmarks (build tag: benchmark)
│   ├── run.sh           # harness entry (build + run, flags through)
│   └── cxx/             # AdsLib-based C++ client + build.sh
├── client/                # Go ADS client (C1–C7 roadmap; target-bound Connect +
# dst-free operations)
│   ├── client.go        # Dial, Connect, Read/Write/ReadWrite, Notifications,
#   # RPC, SymbolInfoRaw, Download, file, port operations
│   ├── read.go, write.go, readwrite.go, symbol.go, rpc.go, notify.go,
#   # device.go, array.go, struct.go, startprocess.go, state.go, port.go
├── cmd/                   # CLI entry points
│   ├── adsclient/       # CLI driving the full command sequence
│   ├── adsrouter/       # router configuration and control
│   └── adsserver/       # server start/stop with sample table
├── integration/           # End-to-end tests (C++ AdsLib client through Go router)
│   ├── client/          # Go test suite for the client API
│   ├── router/          # router interop with C++ AdsLib mock binaries
│   └── server/          # server interop with C++ AdsLib client
├── router/                # Software AMS router (one per PC, port :48898,
#  client port pool 30000–30127, route table, push-port "last ADD wins")
│   ├── router.go        # Router lifecycle (Start/Run/Stop), NetId derivation,
#   # route table, pending request management, reaper
│   ├── dispatch.go      # frame dispatch (local/remote), push-port recording,
#   # per-connection serialization
│   ├── port.go          # port allocation/release/ownership, client-pool
│   ├── register.go      # control-frame handling (open/close/register port)
│   ├── route.go         # route management (AddRoute/DelRoute, dial/read/close)
│   ├── listener.go      # connection accept, frame write, frame handle
│   ├── netid.go         # NetId derivation from IP
│   ├── config.go        # JSON config loading + validation
│   └── config_test.go
├── ads/                   # (duplicate top-level; see third_party/ADS/)
├── server/                # Go ADS server (in-memory symbol table, READ/WRITE/state
# # device-info, file service, RPC, notifications)
│   ├── server.go        # Server core type, NewServer, Name, Table, AddSymbol,
#   # AddReadOnlySymbol, State, SetState, Reconfig, SetFileRoot
│   ├── symboltable.go   # Symbol table (Add/Get/Release/ReadWrite/UploadBlob/
#   # Download/InfoByName/Len/UploadInfo), typeSize/variableSize, encodeSymbolEntry
│   ├── handler.go       # HandleFrame dispatch, read/write/readWrite/readState
#   # writeControl, built-in request parsers (parseReadRequest, parseWriteRequest,
#   # parseReadWriteRequest, parseWriteControlRequest)
│   ├── adsfile.go       # file service (open/read/write/delete/rename/find)
│   ├── array.go         # array symbol support
│   ├── deviceinfo.go    # device-info payload
│   ├── startprocess.go  # startprocess / setnumproc (opt-in, S1)
│   ├── notification.go  # ADD/DEL/ONCHA push, cycle ticker, connWriter serializer
│   ├── rpc.go           # RPC method registry (0xF00D/0xF00E), param validation,
#   # rpcCall, rpcMethodInfo, splitRpcNames/Args
│   └── struct.go        # struct symbol support
├── ads/                   # vendored C++ AdsLib client reference (third_party/ADS/)
│   ├── addr.go, arr.go, cmd.go, control.go, errors.go, frame.go, header.go,
#   # netid.go, nulstring.go, payload.go, plcstring.go, rpc.go, startprocess.go,
#   # struct.go, symbol.go
├── client/                # legacy/alias or duplicate (see top-level client/)
├── router/                # (duplicate or legacy — see top-level router/)
└── Task.md / roadmap.md   # project roadmap and task tracking
```

## Quick Start

```bash
# 1. Build and start the server + router
go run ./cmd/adsserver   # or use the benchmark harness

# 2. Run the CLI client
go run ./cmd/adsclient -h

# 3. Run the benchmark (opt-in, needs AdsLib)
cd benchmark && ./run.sh           # full run (250 ms warmup + 1 s measured)
cd benchmark && ./run.sh -quick    # smoke run

# 4. Run the microbenchmarks
go test -tags benchmark -run '^$' -bench . -benchtime=10x ./benchmark/

# 5. Run the test suite
go test -race -count=1 ./...     # all packages (benchmark inert by default)
go test -tags cxx ./integration/...  # C++ integration (zero skips)
```

## Key Design Decisions

- **One `AmsRouter` per worker**: the Go router's `recordPushPort` keeps one
  claimed port per TCP connection ("last ADD wins"). This mirrors one
  `client.Dial` per worker and makes push routing correct (confirmed by
  push-throughput matching within a few percent of AdsLib C++).

- **Wire parity is exact**: the C++ client (`cxx/bench_client.cpp`) builds
  custom `AmsRequest` frames byte-for-byte (the public C API cannot express
  the name-tail READs 0xF004/0xF009 — `AdsSyncReadReqEx2` conflates AoE
  size with buffer length). The Go client uses the public API where possible
  and supplements with `SymbolInfoRaw` (raw 0xF009) so syminfo hits the wire
  on every op on both sides.

- **`Connect` redesign (2026-12-22)**: `client.Dial` opens the port only;
  `Connect(benchNetIDStr, benchServerPort)` binds the target. A new helper
  `dialBenchClient(gateway)` is used by all three dial sites.

- **Closed-loop load model**: workers saturate (issue next request immediately);
  the concurrency dimension (1 → 4 → 16 → 64) is the offered request-rate
  sweep. `ops/s` is the maximum sustainable throughput at that concurrency.

- **Secure ADS (TLS)**: held by the user (S1 on hold since 2026-12-22 per
  `SECURE_ADS_SPEC.md`; no code written). RPC + rich types took precedence.

## Documentation Roadmap

| File | Purpose |
|------|---------|
| `benchmark/README.md` | Full benchmark harness docs: command set, wire parity, load model, results |
| `benchmark/doc.go` | Package-level doc for the benchmark driver |
| `integration/server/doc.go` | E2E test architecture (C++ AdsLib client → Go router → Go server) |
| `integration/router/doc.go` | E2E test architecture (C++ AdsLib mock binaries → Go router) |
| `router/doc.go` | Router service design + config |
| `server/doc.go` | Server implementation + design rules |
| `client/doc.go` *(planned)* | Client API surface + concurrency model |
| `Task.md` | Project tracking + phase completion |
| `roadmap.md` | Feature roadmap + milestone status |

## Status (2026-12-23)

- **Phase 1–6**: complete (ADS protocol, symbol table, device notifications, RPC +
  rich types, benchmarks)
- **Phase 2 (notifications)**: complete — ADD/DEL + push throughput across concurrency
- **Phase 3 (RPC + rich types)**: complete — server `RegisterRpc2` (generic,
  type-safe) + client `InvokeRpcMethod`, symbol attributes,
  IGrpRpcCall 0xF00D / IGrpRpcMethodInfo 0xF00E
- **Phase 4 (benchmarks)**: complete — 280 rows, zero errors; Go sustains ~90–104%
  of AdsLib C++ throughput across every command/size
- **Secure ADS (TLS)**: **HELD** by user (S1 on hold; see
  `SECURE_ADS_SPEC.md` and the Phase 3/4 notes). No code written.

## Gates (all green)

- `gofmt -l` — clean
- `go vet ./...` — clean
- `staticcheck ./...` — clean (after ST1005 fix in `benchmark/main.go`)
- `staticcheck -tags cxx ./...` — clean
- `go test -race -count=1 ./...` — all packages green; `benchmark [no test files]`
  confirms microbenchmarks inert by default
- `go test -tags cxx ./integration/...` — zero skips
- `go test -tags benchmark -run '^$' -bench . -benchtime=10x ./benchmark/` — 10/10 pass

## Next Steps (user-directed)

- **Secure ADS (TLS)**: unhold per user decision when ready
- **Rich-type extensions** (file access, AdsFile, STARTRESET + SETNUMPROC):
  already implemented in `server/adsfile.go`, `server/startprocess.go`,
  `server/sysserv.go` — see `roadmap.md` Phase 2/3 notes
- **Benchmark regression detection**: regenerate with `./benchmark/run.sh`
  and commit the updated `results/latest.csv` + dated snapshot