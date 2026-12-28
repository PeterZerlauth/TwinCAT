# `plcclient` — manual ADS client for a live PLC

A small command-line tool for poking at a **real** TwinCAT system by hand:
read and write symbols, check the PLC state, and watch values change.

## Description

`plcclient` talks ADS through your existing TwinCAT router — it is
client-only, so the TwinCAT router and the PLC must already be running
(this repo's [router](../../router/README.md) is *not* involved by default,
but `-router` can put it in the middle — see
[Running through the Go router](#running-through-the-go-router)). Think of
it as a lightweight stand-in for Beckhoff's `adstool` CLI — the external
client the [integration harness](../../integration/README.md) drives — for
when you just want to verify one symbol or sanity-check a connection.

## Getting Started

### Dependencies

- A machine that can reach the TwinCAT router (TCP :48898) — typically the
  Windows engineering PC itself.
- The PLC running with the test symbols below imported (or any symbols you
  like — pass them with `-symbol`).
- Go 1.27+, to build. (The binary is pure Go; nothing Beckhoff-side is
  needed.)

### Installing

From a repo checkout:

```bash
git clone https://github.com/PeterZerlauth/TwinCAT.git
cd TwinCAT
```

`run.ps1` (Windows PowerShell) fetches the ADS library with
`go get github.com/PeterZerlauth/TwinCAT@main`, runs the full test
suite against the PLC, and writes the report plus wire trace to
`output.md` next to the script.

### Executing program

```powershell
.\run.ps1
```

Then inspect `cmd/plcclient/output.md` — every check is logged as
`[PASS]`/`[FAIL]` with the raw ADS frames around it.

## Running through the Go router

`-router`, `-target` and `-port` re-point the suite at any router and
target, so the same checks can run **through this repo's router** instead
of the TwinCAT one. That is how the route table and Secure ADS get
verified against a real PLC: our router dials the PLC's TwinCAT router
(TCP :48898 plain, or :8016 for Secure ADS) and tunnels the frames.

1. Copy [`router-secure.json.example`](router-secure.json.example) to
   `router-secure.json` and fill in:
   - `NetId` — any valid AMS NetId that differs from the PLC's and from
     the local TwinCAT router's (the example uses `192.168.255.1.1`).
   - `Address` / `NetId` of `RemoteConnections[0]` — the PLC router
     (NetId `192.168.56.1.1.1` → address `192.168.56.1`).
   - `Tls.Fingerprint` — the SHA-256 (64 hex chars) of the PLC router's
     self-signed certificate, shown in the *About TwinCAT* dialog
     (Compact Edition: `\Hard Disk\TwinCAT\3.1\Target\TcSelfSigned.xml`).
   - `Tls.Username` / `Tls.Password` — a Windows admin account on the PLC
     (Beckhoff default: `admin` / `1`). With credentials the PLC router
     checks them inside TLS and then **adds a route for our router
     automatically** (the `FLAG_ADD_REMOTE` step of Secure ADS) — that is
     the route-add being verified. Drop the credentials later: once the
     route exists, reconnects need no password.
   - Delete the whole `Tls` block for a plain (non-TLS) route test. Note
     the TwinCAT router only accepts plain router↔router connections for
     NetIds registered in its route table (XAE: *SYSTEM → Routes*), while
     the credentialed Secure ADS path self-registers.
2. Start the router (port 48998 avoids clashing with TwinCAT's 48898):

   ```powershell
   go run ./cmd/adsrouter -config cmd/plcclient/router-secure.json
   ```

3. Point the suite at it — the target NetId is the **PLC's**, not
   `127.0.0.1.1.1` (that would mean "the machine the router runs on"):

   ```powershell
   go run ./cmd/plcclient -router 127.0.0.1:48998 -target 192.168.56.1.1.1
   ```

A wrong fingerprint is refused during the TLS handshake; wrong credentials
are refused by the TlsConnectInfo exchange (error code 4); a missing
`FLAG_AMS_ALLOWED` in the response fails the connect. All three are
distinguishable in `output.md`.

## What the suite covers

The run drives the full client API against `127.0.0.1.1.1:851` and logs
every check as `[PASS]`/`[FAIL]`:

1. Connect, ADS state, device state, device information.
2. Symbol listing; typed read of every symbol on the PLC.
3. Symbol info, typed read/write of `MAIN.byByte`.
4. Data-type query, array read/write of `MAIN.arrDint`.
5. Handle create/read/write/delete (0xF003/0xF005/0xF006).
6. Atomic ReadWrite on 0xF003 (name → handle) — the only atomic
   read-write TC3 serves for symbols; value RW on 0xF005 stays
   separate (Read + Write).
7. Name-based read/write (0xF004).
8. STRING/WSTRING round-trips of `MAIN.sText`/`MAIN.sWText`
   (typed API + generic `ReadValue`/`WriteValue`).
9. Struct read/write of `MAIN.stTest`.
10. RPC method calls on `MAIN.fbRpc`: `NoOp` (with an `nCalls`
    read-back proving it ran) and `M_Add(20, 22) == 42`.
11. Typed read/write of every remaining `MAIN` variable.
12. Cycle notifications: register, receive samples, delete.
13. WriteControl without changing the PLC state.

The Markdown summary lands in `result.md`; the console log and wire trace
in `output.md`.

## Test symbols

The integration suite ([`integration/realtc`](../../integration/README.md))
and the manual checks expect a small set of writable symbols on the PLC:

- [`plc/`](plc/) — the declarations as importable TwinCAT XML files
  (`.TcPOU`/`.TcDUT`, one per POU/DUT), with an import-order README.

## Help

- **`dial router: …`** — nothing is listening on the router address; check
  TwinCAT's router (system tray icon → *TwinCAT System Service*) or fix
  `-router`.
- **`connect …: connection refused` / AMS errors** — the NetId or port is
  wrong. `state` against the PLC runtime is the fastest way to confirm the
  pair; remember TC2 runtimes live on port `801`.
- **`symbol not found`** — the symbol name must match the PLC project
  exactly (`MAIN.byByte`, not `byByte`); `list` shows what the PLC actually
  exposes.
- Writes go straight to the running PLC — keep it out of any safety-relevant
  mode while experimenting.

## Authors

- **Peter Zerlauth** — project owner and maintainer.

The implementation was written by an AI coding agent (OpenCode) working
under Peter's direction.

## Version History

Added in the Unreleased (2026-12-28) cycle together with the importable
TwinCAT XML test symbols — full history in
[CHANGELOG.md](../../CHANGELOG.md).

## License

GPL-3.0 — see [LICENSE](../../LICENSE). The vendored C++ reference under
`third_party/ADS/` remains under its own MIT license (Beckhoff Automation
GmbH & Co. KG).

## Acknowledgments

- **Beckhoff Automation GmbH & Co. KG** — the ADS protocol and the C++
  AdsLib reference implementation ([third_party/ADS/](../../third_party/ADS/)),
  whose `adstool` CLI this tool loosely mimics.
- README structure follows [DomPizzie's README template](https://gist.github.com/DomPizzie/7a5ff55ffa9081f2de27c315f5018afc).