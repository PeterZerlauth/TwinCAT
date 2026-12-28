# PLC test symbols — import into TwinCAT XAE

Importable TwinCAT XML for the test symbols the realtc suite
(`integration/realtc/`) and `plcclient` expect on a live PLC. One file
per object; import them into your PLC project in this order:

1. `ST_RealtcTest.TcDUT` — the struct DUT behind `MAIN.stTest`.
2. `FB_RealtcRpc.TcPOU` — the RPC function block behind `MAIN.fbRpc`,
   with the `NoOp` and `M_Add` methods (`{attribute 'TcRpcEnable'}`).
3. `MAIN.TcPOU` — the MAIN program with all test variables; it
   references both objects above, so import it last.

In XAE: right-click the PLC project node → **Add Existing Item…** and
pick each file, then build and activate the project.

All symbols stay writable — the write tests toggle them; keep the PLC
out of safety-relevant run mode while testing.

| Variable | Type | Used by |
|---|---|---|
| `MAIN.byByte` | BYTE | base read/write tests (`REALTC_SYMBOL`) |
| `MAIN.byWord` | WORD | unsigned-write checks; declares `{attribute 'OPC.UA.DA' := '1'}` for the attribute-upload test |
| `MAIN.rReal` | REAL | float-write checks |
| `MAIN.bBool` | BOOL | bool-write checks |
| `MAIN.arrDint` | ARRAY[0..3] OF DINT | array tests (`REALTC_ARRAY`) |
| `MAIN.stTest` | ST_RealtcTest | struct tests (`REALTC_STRUCT`, fields `Counter:3:4,Flag:33:1,Scale:4:4`); TC3 aligns it to 12 bytes — Counter @0, Flag @4, Scale @8 |
| `MAIN.sText` | STRING(31) | string round-trip (`REALTC_STRING`; 32 B on the wire) |
| `MAIN.sWText` | WSTRING(15) | wide-string round-trip (`REALTC_WSTRING`; 32 B on the wire) |
| `MAIN.fbRpc.nCalls` | DINT | RPC proof counter (`REALTC_RPC_COUNTER`) |

`plcclient` requires the 0xF00C upload to carry the `OPC.UA.DA` attribute on
some symbol (`plc/MAIN.TcPOU` declares it on `MAIN.byWord`), and the realtc
suite requires at least one attributed symbol — if either check fails,
re-import `MAIN.TcPOU`, rebuild and re-activate the project.