# Changelog

## [Unreleased — 2026-12-24]

### Added
- **Generic RPC registration `server.RegisterRpc2`**: the public, type-safe way to
  host an RPC method — `RegisterRpc2(s, "MAIN.calc", "Sum", func(a, b int32) int32 {…})`.
  It reflects over the handler's signature: any number of inputs, automatic Go→ADS type
  mapping (bool, int8/16/32/64, uint8/16/32/64, float32/64, and a void return), and
  descriptive registration-time errors for unsupported types. Variable-size types
  (STRING/WSTRING/BIGTYPE) and OUT parameters stay internal — they are not part of the
  public API.
- **Symbolic name-based server hooks** `OnReadBySymbol`/`OnWriteBySymbol`/
  `OnReadWriteBySymbol`: serve value-by-name (`IGrpSymValByName`) access through the
  symbol table, alongside the raw index-group/offset hooks.

### Changed
- **RPC registration**: the manual `RpcMethod`/`RpcParam`/`RegisterRpcMethod` are now
  unexported implementation details; `RegisterRpc2` is the only public registration
  API. The examples (`cmd/adsserver`) and tests were migrated to it. The wire format
  and the client's `InvokeRpcMethod` are unchanged.

## [0.5.0-pre-release-2026-12-23] — Pre-Release

### Added
- **Phase 4 benchmark harness**: Go vs AdsLib C++ comparison across full command set
  - 280-row results table (`benchmark/results/latest.csv`), zero errors on every row
  - Go sustains ~90–104% of AdsLib C++ throughput across all commands and payload sizes
  - Only gap: 64 KiB–1 MiB writes at concurrency 64 (56–71%, payload-copy cost)
  - Push rate matches within a few percent (~950 pushes/s at conc=1 = 1 ms server floor)
- **10 in-process `testing.B` microbenchmarks** behind `//go:build` tag:
  - FrameEncode/Decode, SymbolGetByName/ByHandle, SymbolInfoByName,
  - SymbolUploadBlob, HandlerReadByHandle/ReadWrite/ReadState, RouterDispatchRead
- **Dated snapshots** alongside `latest.csv` in `benchmark/results/` (e.g. `2026-12-23.csv`)
- **Wire-parity documentation**: custom `AmsRequest` frames byte-for-byte (C++ client),
  name-tail READs 0xF004/0xF009, one `AmsRouter` per worker
- **Client.SymbolInfoRaw** (raw 0xF009) so symbol info hits the wire on every op
- **`Connect` redesign** (`Dial` + `Connect` separation) used by all three dial sites
- **Full ADS server**: READ/WRITE/READ_WRITE/READ_STATE/WRITE_CONTROL/READ_DEVICE_INFO
- **Symbol index groups** 0xF003–0xF00C, 0xF100
- **Device notifications**: ADD 0x06 / DEL 0x07 / push 0x08 (SERVERCYCLE/ONCHA)
- **RPC support**: IGrpRpcCall 0xF00D / IGrpRpcMethodInfo 0xF00E

### Changed
- **Task.md**: Phase 4 checked off (`[x]`); Phase 3 stale checkbox also ticked
- **roadmap.md**: Phase 4 section marked COMPLETE; status line updated to "Phase 3 (RPC + rich types) done; Phase 4 (benchmarks) done. Remaining: Secure ADS (TLS) — held by user"
- ** benchmark/README.md**: expanded wire-parity section, full-run results summary, dated-snapshot note
- **benchmark/doc.go**: enhanced package doc with design rationale
- **integration/server/doc.go**: detailed E2E test architecture
- **integration/router/doc.go**: test purpose + build instructions
- **Root README.md**: created — comprehensive pre-release overview

### Fixed
- **staticcheck ST1005**: benchmark/main.go error strings capitalized → lowercase ("parse C++ results row %d: %v")
- **Task.md**: Phase 3 checkbox from `[ ]` → `[x]` (was stale despite complete result text)
- **roadmap.md status line**: updated from "Phase 3" to "Phase 4" completion

### Known
- **Secure ADS (TLS)**: held by user (S1 on hold since 2026-12-22; `SECURE_ADS_SPEC.md`)
  — no code written yet; RPC + rich types took precedence
- Benchmark harness is **opt-in** (`//go:build benchmark`); never part of default `go test ./...`
- C++ client requires prebuilt `integration/server/build/AdsLib/libAdsLib.a`

---
*Pre-release generated 2026-12-23. See git tag `v0.5.0-pre-release-2026-12-23` for the exact commit.*