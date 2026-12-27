# TwinCAT ADS — Go implementation

A dependency-free Go implementation of Beckhoff's **ADS** (Automation Device
Specification) protocol — the wire protocol that TwinCAT PLCs and Beckhoff's
tools speak. The goal is full parity with Beckhoff's C++ **AdsLib** on the
server side: existing ADS clients (AdsLib-based tools, Beckhoff's AdsTool
CLI, your own C++ code) can talk to a Go server unchanged, byte for byte.

Everything here is standard-library Go — no external dependencies, no CGO.

## The stack

A real TwinCAT system is wired as one router per PC, with clients and servers
opening AMS ports on it. This repository mirrors that shape:

- **[Router](router/README.md)** (`router/`) — one per PC, listens on TCP
  :48898. It owns the AMS port namespace (client ports 30000–30127), routes
  frames to local servers or to other routers, and can tunnel router↔router
  traffic over TLS (Secure ADS). It is configured from a JSON file. API:
  [router/README.md](router/README.md), design:
  [router/roadmap.md](router/roadmap.md).
- **[Server](server/README.md)** (`server/`) — an ADS server with an
  in-memory symbol table: you add symbols in Go, and any ADS client can read
  and write them. It serves the full command set (below), device
  notifications, RPC methods, file access, and handler override hooks.
  API: [server/README.md](server/README.md), design:
  [server/roadmap.md](server/roadmap.md).
- **[Client](client/README.md)** (`client/`) — a synchronous client
  (blocking request/response, one outstanding request per port), mirroring
  AdsLib's `AdsSyncApi` style. API: [client/README.md](client/README.md),
  design: [client/roadmap.md](client/roadmap.md).
- **[Protocol](ads/roadmap.md)** (`ads/`) — the wire format itself: AMS
  NetIds, headers, frames, symbol entries, data types, RPC codecs. Pure
  functions, heavily unit-tested. Details:
  [ads/roadmap.md](ads/roadmap.md).

Three runnable services live in `cmd/`: `adsrouter`, `adsserver`, and
`adsclient`.

## Quick start

On one machine, three terminals are all it takes:

```bash
# 1. Router — NetId is this router's AMS identity: use a real
#    IP-based value (what a router derives from the machine's address),
#    never the loopback 127.0.0.1.1.1. Local clients can always reach
#    same-host servers through the localhost alias 127.0.0.1.1.1,
#    whatever this value is — the router treats the alias as a local
#    target. For a multi-PC setup add RemoteConnections — see
#    config.json.example and router/roadmap.md.
cat > config.json <<'EOF'
{
  "AmsRouter": {
    "Name": "LocalSystem",
    "NetId": "169.168.0.1.1.1",
    "TcpPort": 48898
  }
}
EOF
go run ./cmd/adsrouter -config config.json

# 2. Server — registers on the local router and serves a small sample
#    symbol table (MAIN.byByte, MAIN.iInt, …) on AMS port 26000.
go run ./cmd/adsserver -port 26000

# 3. Client — demo that reads and writes MAIN.byByte on that server.
go run ./cmd/adsclient
```

The server and client libraries are just as usable on their own:
`server.NewServer` + `Table().Add(...)` + `Serve`, and
`client.NewClient` + `Connect` + typed `Read`/`Write`.

## What is implemented

- **Full ADS command set**: READ, WRITE, READ_WRITE, READ_STATE,
  WRITE_CONTROL, READ_DEVICE_INFO.
- **Symbol index groups** 0xF003–0xF00C (read/write by name and handle,
  symbol info, version, symbol upload/download) and 0xF100.
- **Device notifications**: ADD/DEL registration plus pushes in both
  SERVERCYCLE and SERVERONCHA modes.
- **Rich types**: every fixed-size ADS type, STRING/WSTRING (PLC buffer
  semantics), BIGTYPE blobs, fixed-size arrays, and packed structs.
- **RPC method invocation** (0xF00D/0xF00E): `RegisterRpc2` on the server,
  struct-based `InvokeRpc` on the client.
- **System services**: file access (AdsFile equivalent, jailed to a root
  directory), SysServ state + reconfig, opt-in process spawning
  (STARTPROCESS/SETNUMPROC).
- **Secure ADS** (router↔router TLS): self-signed certificates with
  fingerprint pinning, shared CA, and username/password auth (S1–S4),
  covered end-to-end by integration tests. Pre-shared keys (S5) remain a
  documented gap — see [SECURE_ADS_SPEC.md](SECURE_ADS_SPEC.md).

## Verified against Beckhoff's own clients

The integration harness drives the Go stack with the vendored C++ AdsLib and
Beckhoff's AdsTool CLI (`integration/...`): device state, typed and raw
reads/writes, symbol upload, file service, and error paths — byte-level wire
parity. The harnesses need a one-time C++ build
(`integration/*/cxx/build.sh`); afterwards:

```bash
go test -tags cxx ./integration/...
```

## Performance

The Go stack is benchmarked against AdsLib C++ across the full command set,
payload sizes 1 B → 1 MiB, and client concurrency 1 → 64: 280 measured cells,
zero errors. Go sustains roughly 90% of AdsLib throughput on average; the one
systematic gap is large (64 KiB–1 MiB) writes at high concurrency. Method and
full results: [benchmark/README.md](benchmark/README.md) and
[benchmark/results/latest.csv](benchmark/results/latest.csv).

## Testing

```bash
go test -race -count=1 ./...           # full Go suite (the correctness gate)
go test -tags cxx ./integration/...    # C++ AdsLib + AdsTool harnesses
go test -tags benchmark ./benchmark/   # opt-in in-process microbenchmarks
golangci-lint run                      # lint gate (CI runs it on Linux)
```

## Documentation map

| Document | What's in it |
|---|---|
| [roadmap.md](roadmap.md) | Master plan: milestones, phases, design decisions |
| [ads/roadmap.md](ads/roadmap.md) | Wire protocol details (steps A1–A7) |
| [router/README.md](router/README.md) | Router public API + config format |
| [router/roadmap.md](router/roadmap.md) | Router service: ports, routes, dispatch, TLS (R1–R8) |
| [client/README.md](client/README.md) | Client public API reference |
| [client/roadmap.md](client/roadmap.md) | Client design history (C1–C7) |
| [server/README.md](server/README.md) | Server public API reference |
| [server/roadmap.md](server/roadmap.md) | Server: symbol table, handler, notifications (S1–S10) |
| [SECURE_ADS_SPEC.md](SECURE_ADS_SPEC.md) | Secure ADS (TLS) specification + S1–S6 roadmap |
| [GO-PORT-ANALYSIS.md](GO-PORT-ANALYSIS.md) | File-by-file analysis of the C++ reference |
| [benchmark/README.md](benchmark/README.md) | Benchmark harness, wire parity, results |
| [CHANGELOG.md](CHANGELOG.md) | Version history |

## License

GPL-3.0 — see [LICENSE](LICENSE). The vendored C++ reference under
`third_party/ADS/` remains under its own MIT license (Beckhoff Automation
GmbH & Co. KG); MIT code may be included in a GPL-3.0 work, and that tree
keeps its original notice.
