# realtc test symbols — TwinCAT 3 import files

The integration suite's test symbols as importable TwinCAT XML — one file
per POU/DUT, no hand-typing.

## Description

These are the XML counterparts of
[`../realtc_test_symbols.st`](../realtc_test_symbols.st), in the native
Beckhoff object format. Import them into your TwinCAT 3 PLC project
(XAE → *Add New Item…* → **Existing file**, or drag onto the project)
instead of hand-typing the declarations.

| File | Object | Kind | Used by |
|---|---|---|---|
| `ST_RealtcTest.TcDUT` | `ST_RealtcTest` | DUT (struct) | `REALTC_STRUCT` |
| `MAIN.TcPOU` | `MAIN` | program | `REALTC_SYMBOL`, `REALTC_ARRAY`, `REALTC_STRUCT`, RPC |
| `FB_RealtcRpc.TcPOU` | `FB_RealtcRpc` + `NoOp` method | function block | RPC (`REALTC_RPC_METHOD=NoOp`) |

## Getting Started

### Dependencies

- TwinCAT 3 (XAE) with a PLC project, on the engineering PC.
- The [integration suite](../../../integration/README.md) (`realtc` build
  tag) or [`plcclient`](../README.md), to exercise the symbols afterwards.

### Installing

Import in this order — TwinCAT resolves type references at build time, but
this order keeps the project error-free while you work:

1. `ST_RealtcTest.TcDUT` (the struct type)
2. `FB_RealtcRpc.TcPOU` (the function block + `NoOp` method)
3. `MAIN.TcPOU` (references both of the above)

### Executing program

Then **build** and **activate** the PLC project, and verify from a shell
that can reach the router:

```bash
./cmd/plcclient/run.sh state          # PLC up?
./cmd/plcclient/run.sh -symbol MAIN.byByte read
./cmd/plcclient/run.sh list           # the symbols should all be there
```

## Help

- **MAIN**: if your project already has a `MAIN` with logic, do *not* import
  this file — copy only the `VAR … END_VAR` block from it into your existing
  `MAIN`. The realtc suite never calls into the implementation.
- All symbols stay **writable**; the write tests toggle them. Keep the PLC
  out of safety-relevant run mode while testing.
- `NoOp` is parameterless with no return value — the RPC test invokes
  `InvokeRpc(MAIN.fbRpc, "NoOp", nil, nil)`.
- The `Id` GUIDs and `LineIds` are editor metadata; TwinCAT regenerates them
  on first save, so re-importing over an existing object is safe.
- Symbols missing after activation? Check the build succeeded (type errors
  usually point at import order) and that the project is *activated*, not
  just built.

## Authors

- **Peter Zerlauth** — project owner and maintainer.

The implementation was written by an AI coding agent (OpenCode) working
under Peter's direction.

## Version History

Added in the Unreleased (2026-12-28) cycle alongside `plcclient` — full
history in [CHANGELOG.md](../../../CHANGELOG.md).

## License

GPL-3.0 — see [LICENSE](../../../LICENSE). The vendored C++ reference
under `third_party/ADS/` remains under its own MIT license (Beckhoff
Automation GmbH & Co. KG).

## Acknowledgments

- **Beckhoff Automation GmbH & Co. KG** — the ADS protocol, TwinCAT 3, and
  the C++ AdsLib reference implementation
  ([third_party/ADS/](../../../third_party/ADS/)).
- README structure follows [DomPizzie's README template](https://gist.github.com/DomPizzie/7a5ff55ffa9081f2de27c315f5018afc).