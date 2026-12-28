# realtc test symbols — TwinCAT 3 import files

XML counterparts of [`../realtc_test_symbols.st`](../realtc_test_symbols.st),
in the native Beckhoff object format (one file per POU/DUT). Import these
into your TwinCAT 3 PLC project (XAE → *Add New Item…* → **Existing file**,
or drag onto the project) instead of hand-typing the declarations.

| File | Object | Kind | Used by |
|---|---|---|---|
| `ST_RealtcTest.TcDUT` | `ST_RealtcTest` | DUT (struct) | `REALTC_STRUCT` |
| `MAIN.TcPOU` | `MAIN` | program | `REALTC_SYMBOL`, `REALTC_ARRAY`, `REALTC_STRUCT`, RPC |
| `FB_RealtcRpc.TcPOU` | `FB_RealtcRpc` + `NoOp` method | function block | RPC (`REALTC_RPC_METHOD=NoOp`) |

## Import order

TwinCAT resolves type references at build time, but import in this order to
keep the project error-free while you work:

1. `ST_RealtcTest.TcDUT` (the struct type)
2. `FB_RealtcRpc.TcPOU` (the function block + `NoOp` method)
3. `MAIN.TcPOU` (references both of the above)

Then **build** and **activate** the PLC project.

## Notes

- **MAIN**: if your project already has a `MAIN` with logic, do *not* import
  this file — copy only the `VAR … END_VAR` block from it into your existing
  `MAIN`. The realtc suite never calls into the implementation.
- All symbols stay **writable**; the write tests toggle them. Keep the PLC out
  of safety-relevant run mode while testing.
- `NoOp` is parameterless with no return value — the RPC test invokes
  `InvokeRpc(MAIN.fbRpc, "NoOp", nil, nil)`.
- The `Id` GUIDs and `LineIds` are editor metadata; TwinCAT regenerates them on
  first save, so re-importing over an existing object is safe.

---

*Part of [TwinCAT / ADS in Go](../../../README.md) · © Peter Zerlauth · GPL-3.0 — see [LICENSE](../../../LICENSE) · [CHANGELOG](../../../CHANGELOG.md)*
