# `plcprober` — read-only probe for a real PLC

A small tool that verifies connectivity to a **real** TwinCAT
system from a machine on its LAN, and records everything into a
markdown report that can be shared for remote analysis.

## What it does (and doesn't)

It is strictly **read-only** — it never writes to the PLC:

1. PortConnect handshake → learns the router's AMS NetId.
2. `ReadState` — ADS state + device state.
3. `ReadDeviceInfo` — PLC identity (name, version, build).
4. `ListSymbols` (index groups 0xF00C/0xF00B) — the symbol table.
5. Optionally reads named symbols (`-read`).

The full report goes to stdout **and** to a markdown file
(`report.md` by default, `-out` to change), so it can be pasted,
diffed, or attached to an issue.

## Getting Started

### Dependencies

- A machine on the PLC's network that can reach the AMS router
  (TCP :48898) — e.g. the engineering PC itself.
- Go 1.27.5+ to build, **or** the prebuilt `plcprober` binary
  (x86_64 Linux, gitignored — not committed).

### Build and run

```bash
cd cmd/plcprober
go build -o plcprober .     # or: go run .
./plcprober                 # defaults: 192.168.0.8:48898, auto NetId, port 851
```

The report lands in `report.md` in the directory you ran from.

### Flags

| Flag | Default | Meaning |
|---|---|---|
| `-router` | `192.168.0.8:48898` | AMS router host:port |
| `-netid` | `auto` | Target NetId; `auto` = the router's NetId |
| `-port` | `851` | Target AMS port (TwinCAT PLC runtime) |
| `-read` | — | Comma-separated symbols to read, e.g. `MAIN.byByte,MAIN.stTest` |
| `-timeout` | `5s` | Per-operation timeout |
| `-out` | `report.md` | Report file to write |
| `-v` | off | Log the ADS protocol |
| `-discover` | off | UDP broadcast search instead of the TCP probe |
| `-broadcast` | `255.255.255.255:48899` | Discovery broadcast target |

### NetId discovery

The router's own NetId is learned from the PortConnect handshake
and printed in the report header. `-netid auto` (the default)
targets that NetId — correct whenever the PLC runtime runs on the
router machine (CX controllers, PC-based PLCs). If the PLC lives
on a *different* machine than the router, pass its NetId
explicitly (find it in TwinCAT XAE: **System → Routes**).

### Broadcast search (`-discover`)

If TCP :48898 times out — wrong address, host down, or a
firewall — run the AMS broadcast search instead:

```bash
./plcprober -discover
```

It sends the AMS **SERVERINFO** UDP request (the same one the
vendored AdsLib uses — cookie `0x71146603`, service id 1) to
UDP :48899 on every network the PC is attached to: the limited
broadcast, each interface's directed broadcast, and a unicast
to the `-router` host. Every TwinCAT system that hears it
answers with its AMS NetId, computer name, and route name, and
the report tabulates them. Feed a discovered NetId back as
`-netid` for the normal probe.

`-broadcast <addr>` overrides the broadcast target (e.g.
`192.168.0.255:48899` for one specific subnet).

## Exit codes

- `0` — report written; probe OK or PARTIAL (some ops failed).
- `1` — probe FAILED (router unreachable / connect failed).
- `2` — bad flags.