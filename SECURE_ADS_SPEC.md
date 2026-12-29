# Secure ADS (TLS) — Port Specification

Status: **S1–S4 implemented** (2026-12-23/24: commits f4cfb0e, e2a1fde,
198f629, 2590181; real-PLC verification 2026-12-29, §14 item 5). S5 (PSK)
is a decided gap (§13 S5); the S6 extras are unimplemented — tracked in
`roadmap.md` ("Secure ADS — full-support gap list", 2026-12-29). This
document is the research output the user asked for on 2026-12-22:
investigate Secure ADS from the official Beckhoff documentation and the
vendored C++ reference, and define what a Go port would look like.

Sources:

- Beckhoff doc TE1000 *"Handbuch TwinCAT 3 Secure ADS"*, v1.2 (2020-11-09),
  `download.beckhoff.com/download/document/automation/twincat3/Secure_ADS_DE.pdf`
  (local copy: research notes; available from TwinCAT 3.1 Build 4024.0).
- Current Beckhoff Infosys pages "Secure ADS" (topic
  `tc3_grundlagen/10696077451` + sub-pages: Allgemeine Beschreibung,
  Limitierungen, Voraussetzungen, Technische Einführung, Konfiguration,
  SSC/PSK/CA/Gerichtete/Abschalten/Logging), fetched 2026-12-29. Verified
  **content-identical to TE1000 v1.2** — same SSC/PSK/CA modes,
  Unidirectional, Abschalten, Logging — so no spec re-research was needed.
- Vendored C++ reference `third_party/ADS` (Beckhoff/ADS, submodule @
  113.0.39-1): `AdsLib/TlsConfig.h`, `AdsLib/TlsSocket.h`,
  `AdsLib/standalone/TlsSocket.cpp`, `AdsLib/GatewayConfig.h`,
  `AdsLib/AmsConnection.h`, `AdsLib/AmsSocket.h`, `AdsLib/AmsLib.cpp`.
- This repo: `roadmap.md` (Secure ADS listed as deferred), `ads/addr.go`
  (already defines `SecurePort = 8016`), `GO-PORT-ANALYSIS.md` §10/§13
  (TLS deferred; a 16-test `TestTls` plan is sketched there and reused as the
  test-plan seed below).

## 1. What Secure ADS is

Secure ADS is **not a new protocol** — it is exactly the same ADS command set
(READ, WRITE, device notifications, symbol upload, ...) carried over a
**TLS-encrypted transport** instead of plain TCP:

- Plain ADS: AMS/TCP on **port 48898** (0xBF02), 6-byte AMS/TCP header +
  32-byte AoE header + payload per frame.
- Secure ADS: TLS on **port 8016**, and **the 6-byte AMS/TCP header is
  dropped** — only the 32-byte AoE header precedes the payload. C++ reference
  (`AmsSocket.h`): *"Plain ADS puts an AMS/TCP header in front of each frame,
  Secure ADS doesn't. Everything Secure ADS does differently is virtual."*
- TLS version: **TLS 1.2** is what TwinCAT routers speak today; the C++
  reference negotiates min 1.2 / max 1.3 (target picks; never both at once).
- In real TwinCAT, TLS terminates **between two TwinCAT routers** (or between
  a router and a direct connection). Apps on a device keep talking plain ADS
  to their local router; the router does the encryption. It is therefore
  **transport encryption, not end-to-end**: every local app on a device shares
  the same encrypted connection, exactly like plain ADS routes.
- Security caveat from the doc: an ADS connection (secure or not) grants
  **full access** to the connected system (Beckhoff Security Advisory
  2017-01). TLS protects the channel, not the data model.

Consequences for this repo:

1. The Go **client** can speak Secure ADS directly (this mirrors AdsLib, whose
   TLS lives in the connection/socket layer — scope option A below).
2. The Go **router** can speak Secure ADS to another router (this mirrors the
   real TwinCAT deployment — scope option B below).
3. Server-side: a Go server registered behind a plain local router is
   unaffected; a Go server exposed directly would need a TLS listener.

## 2. Connection sequence (from the C++ reference)

`TlsSocket::connectTmms` does all of the following within the configured
connect timeout (`GatewayConfig::connectTmms`, default 20000 ms —
deliberately longer than the 5 s ADS request timeout because it covers TCP +
handshake + info exchange):

1. **TCP connect** to the target host, port **8016**.
2. **TLS handshake** (non-blocking loop; `SSL_ERROR_WANT_READ/WANT_WRITE`
   awaited with a deadline; unexpected EOF or zero-return → "connection
   closed by remote"; deadline → timeout error).
3. **TlsConnectInfo exchange** — a small application-level handshake *inside*
   the TLS channel: the client sends its TlsConnectInfo **first**, the target
   answers with its own (see §3). The response must carry
   `FLAG_RESPONSE` and `FLAG_AMS_ALLOWED`, and error code 0.
4. **AMS frames** flow as normal, but without the 6-byte AMS/TCP header.

Trust establishment per mode (see §4):

- SHARED_CA: `SSL_VERIFY_PEER` against the CA file, **no hostname check**
  (targets are addressed by IP; the CA guarantees "one of ours").
- SELF_SIGNED: `SSL_VERIFY_NONE` at the TLS layer; instead the **SHA-256
  fingerprint of the peer certificate is pinned** after the handshake
  (`CheckFingerprint`, exact byte compare).
- PSK: TwinCAT-side only (see §4.2); the C++ reference does not implement a
  PSK client mode.

## 3. TlsConnectInfo wire format

A fixed **64-byte little-endian part**, then an optional variable rest.
Version = **1**. Constants: `HOSTNAME_SIZE = 32` (hostname room inside the
fixed part), `HOSTNAME_MAX = 1024` (TwinCAT refuses longer hostnames,
including the NUL).

Fixed part layout:

| Offset | Size | Field |
|-------:|-----:|-------|
| 0  | 2 | u16 total length (fixed + variable rest) |
| 2  | 2 | u16 flags |
| 4  | 1 | u8 version (= 1) |
| 5  | 1 | u8 error code |
| 6  | 6 | AmsNetId (6 bytes) |
| 12 | 1 | u8 username length **including NUL** (0 = none) |
| 13 | 1 | u8 password length (only meaningful if username non-empty) |
| 14 | 2 | u16 hostnameLength — **set only if the hostname exceeds the fixed part** (length incl. NUL); remainder follows the fixed part |
| 16 | 16| reserved |
| 32 | 32| hostname, first 32 bytes; NUL ends it within the field |

Variable rest (only when hostnameLength > 32, or credentials present):

1. hostname remainder + NUL (if hostnameLength > 32),
2. username + NUL,
3. password + NUL.

Each credential length is ≤ 0xFF including the NUL. Encoding truncates the
hostname to `HOSTNAME_MAX - 1` characters "like TwinCAT". Decoding reads the
fixed part, then `strnlen`s the 32-byte hostname field.

Flags (bitmask, little-endian u16):

| Flag | Value | Meaning |
|------|------:|---------|
| `FLAG_RESPONSE`       | 0x0001 | this is a response |
| `FLAG_AMS_ALLOWED`    | 0x0002 | target permits AMS traffic (required in responses) |
| `FLAG_SERVER_INFO`    | 0x0004 | |
| `FLAG_OWN_FILE`       | 0x0008 | |
| `FLAG_SELF_SIGNED`    | 0x0010 | sender uses a self-signed certificate |
| `FLAG_IP_ADDR`        | 0x0020 | address given as IP |
| `FLAG_IGNORE_CN`      | 0x0040 | ignore certificate CommonName |
| `FLAG_ADD_REMOTE`     | 0x0080 | ask target to add a route for our certificate |
| `FLAG_FORCE_PWD_CHECK`| 0x0100 | check the password even if the certificate is already trusted |

Error codes (byte at offset 5):

| Code | Meaning |
|-----:|---------|
| 0 | no error |
| 1 | unsupported TlsConnectInfo version |
| 2 | certificate does not match hostname |
| 3 | unknown certificate |
| 4 | unknown user or wrong password |

Client request construction (C++ reference):

- version = 1; netId = local NetId, or derived from our IP as `<ip>.1.1`
  (router behavior); hostname = configured hostname or `gethostname()`.
- SELF_SIGNED mode → set `FLAG_SELF_SIGNED`.
- With username/password → additionally set
  `FLAG_ADD_REMOTE | FLAG_IP_ADDR | FLAG_IGNORE_CN | FLAG_FORCE_PWD_CHECK`
  and append the credentials. The target then adds a route for our
  certificate so later connections need no credentials; credentials are
  always checked, so wrong ones fail loudly.

Response validation:

- length ≥ 64 and `FLAG_RESPONSE` set;
- error ≠ 0 → refused (use the error code text);
- `FLAG_AMS_ALLOWED` **required** ("like the TwinCAT router, we need the
  target's permission");
- any extra bytes (long-hostname remainder + credentials) are read and
  discarded.

Fingerprint pinning (SELF_SIGNED): SHA-256 digest of the peer certificate
compared byte-exact against the configured fingerprint (hex, case-agnostic,
`:`/space ignored, exactly 32 bytes). Mismatch → "fingerprint mismatch".

## 4. Trust modes and configuration

TwinCAT supports three key-exchange methods (TE1000). The C++ reference
implements the two client-side ones as `TlsConfig::Mode`.

### 4.1 SSC — self-signed certificate (TwinCAT default since 4024.0)

- TwinCAT generates a self-signed certificate at first start; validity fixed
  to 2000-01-01 .. 2061-01-01 (deliberately over-long so a wrong clock does
  not break communication).
- The fingerprint is shown in the *About TwinCAT* dialog (Compact Edition:
  `\Hard Disk\TwinCAT\3.1\Target\TcSelfSigned.xml`). In XAE it is displayed
  informatively after discovery — **not** crypto-secured; the authoritative
  check is the route-setup dialog's "Compare with" field (green/red).
- The target accepts a route if the requester logs in with a valid system
  account with admin rights (credentials travel encrypted inside TLS).
- On CE + Build 4024.5 the hostname is always written into
  `StaticRoutes.xml`, even when the route was created from an IP (manual fix
  needed where hostname lookup is unavailable).
- Go mapping: `TlsConfig.Mode = SELF_SIGNED` equivalent — pin the peer's
  SHA-256 fingerprint, `InsecureSkipVerify` at the TLS layer, then verify the
  fingerprint post-handshake. Generating a self-signed cert for tests is one
  `openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -subj "/CN=name"
  -keyout cert.pem -out cert.pem` (or pure Go `crypto/x509` CreateCertificate).

### 4.2 PSK — pre-shared keys (TwinCAT-side only)

- Configured on the target in `C:\TwinCAT\3.x\Target\StaticRoutes.xml`:

  ```xml
  <Server>
    <Tls>
      <Psk><Identity>ID</Identity><Pwd>secret</Pwd></Psk>
    </Tls>
  </Server>
  ```

- No expiry; stored in **plaintext** (not hashed); intended for maintenance
  personnel and can be person-bound. Applied when the router re-initializes
  (RUN→CONFIG or CONFIG→CONFIG).
- A route added with PSK credentials, on success, stores a concrete route on
  the target for future connections.
- Go mapping: **not implemented by the C++ reference client**. Go's
  `crypto/tls` supports PSK via `tls.Config`... in practice only through
  custom `CipherSuites`/RfcCipher naming or a `GetClientSessionCache`-style
  hook — stdlib TLS 1.3 PSK (RFC 8446 `psk_dhe_ke`) is not exposed directly;
  TLS 1.2 PSK suites are deprecated/removed. **Recommendation: defer PSK**
  (document it; TwinCAT-to-TwinCAT PSK interop would need research into
  whether Go can negotiate it at all).

### 4.3 Customer CA certificates

- Target config in `StaticRoutes.xml`:

  ```xml
  <Server>
    <Tls IgnoreCn="true">
      <Ca>rootCA.pem</Ca>
      <Cert>ipc.crt</Cert>
      <Key>ipc.key</Key>
    </Tls>
  </Server>
  ```

  (`<KeyPwd>` for password-protected keys; `.der` and `.pem` both accepted.)
- The certificate's **CommonName must equal the connection name** used at
  connect time, unless `IgnoreCn="true"`.
- If both sides hold certificates from a shared CA, a route can be created
  with no further information.
- Route files produced by OpenSSL (from the doc):

  ```
  openssl genrsa -out rootCA.key 2048
  openssl req -x509 -new -nodes -key rootCA.key -sha256 \
      -subj "/C=DE/.../CN=RootCA" -days 3600 -out rootCA.pem
  # per side:
  openssl genrsa -out side.key 2048
  openssl req -new -key side.key -subj "/CN=<name or IP used at connect>" -out side.csr
  openssl x509 -req -CA rootCA.pem -CAkey rootCA.key -CAcreateserial \
      -days 360 -in side.csr -out side.crt
  ```

- Go mapping: `TlsConfig.Mode = SHARED_CA` equivalent — `RootCAs` pool from
  `caFile`, client cert+key from `certFile`, **no hostname verification**
  (targets are addressed by IP), which matches the C++ reference exactly.

### 4.4 TwinCAT-side operational knobs (for interop testing)

- Ports: plain ADS TCP 48898 (0xBF02), Secure ADS TCP 8016, discovery UDP
  48899 (0xBF03).
- Disable listeners (registry `HKLM\SOFTWARE\[WOW6432Node\]Beckhoff\TwinCAT3\System`):
  `DisableAdsTcpListening`, `DisableAdsTlsListening`, `DisableAdsDiscovery`
  (set to 1).
- `StaticRoutes.xml` attribute `SecureOnly="True"`: the port stays open but
  no ADS traffic is allowed over it.
- Failed Secure ADS connections are logged to the Windows event log
  (Application) via the TwinCAT tray icon.
- **Unidirectional (directed) routes**: a system can refuse to accept ADS
  *requests* over a route while still sending them (XAE→XAR workflow). XML:
  `<Route Unidirectional="true">` with `<Flags>128</Flags>` and a `<Tls>`
  child. For the Go port this is a router-side policy flag; note it but do
  not prioritize.

## 5. C++ reference API surface to mirror

Client-side configuration (`AdsLib/TlsConfig.h`):

```cpp
enum Mode { NONE, SHARED_CA, SELF_SIGNED };
struct TlsConfig {
  Mode mode = Mode::NONE;
  std::string certFile;    // our cert + chain + private key in ONE PEM,
                           // or an OpenSSL store URI (hardware keys, §6)
  std::string caFile;      // SHARED_CA: the CA that signed both sides
  std::string fingerprint; // SELF_SIGNED: SHA-256 of the target cert (hex)
  std::string username;    // SELF_SIGNED, optional: target adds a route for us
  std::string password;
  std::string hostname;    // announced to the target; default: our hostname
};
```

Validation rules: SHARED_CA requires certFile + caFile; SELF_SIGNED requires
certFile + a 32-byte fingerprint + (username empty or both set); NONE with
TLS requested → error.

Routing API (`AdsLib.h` / `AmsRouter`):

- `AdsAddRouteEx(ams, ip, connectTmms)` — plain.
- `AdsAddRouteSharedCa(ams, ip, certFile, caFile, connectTmms)` — secure.
- `AdsAddRouteSelfSigned(ams, ip, certFile, fingerprint, username, password, connectTmms)` — secure.
- `AdsDelRoute`, `AdsSetLocalAddress`; the secure variants default to TCP 8016.
- `GetRemoteFingerprint(remote, &fingerprint)` — fetch the target's cert
  fingerprint (used to populate SELF_SIGNED config).
- Connection sharing (`AmsConnection::Carries`): plain connections share only
  with plain; secure connections require **same certificate + same trust +
  same hostname** to share; credentials only matter while connecting (a route
  created without credentials may share a connection that had some; with
  credentials they must match). Routes with different TLS settings are kept
  apart.
- Error behavior: incomplete TLS settings → `ADSERR_CLIENT_INVALIDPARM` from
  AddLocalRoute; a build without TLS support → `ADSERR_DEVICE_SRVNOTSUPP`
  for anything but plain.

## 6. Go port mapping

### 6.1 What stdlib Go covers (no cgo needed)

- **TLS 1.2/1.3**: `crypto/tls` — full X.509 verification, CA pools, client
  certificates, fingerprint pinning can be done manually from
  `tls.Conn.ConnectionState().PeerCertificates[0]` + `crypto/sha256`.
- **Concurrency model is simpler than C++**: `tls.Conn` allows one concurrent
  reader and one concurrent writer natively — the C++ `m_SslMutex`/
  `m_WriteMutex`/receiver-thread machinery and the custom non-blocking BIO
  (MSG_NOSIGNAL etc.) have **no Go equivalent needed**.
- **Self-signed cert generation for tests**: pure Go `crypto/x509`
  (CreateCertificate) — no openssl dependency in the test suite.
- **TlsConnectInfo codec**: trivial pure-Go byte layout, fits the existing
  `ads` package style (like `header.go`/`frame.go`).

### 6.2 Framing change

Secure frames have **no 6-byte AMS/TCP header** — only the 32-byte AoE
header + payload. Current `ads.EncodeFrame`/`ads.DecodeFrame` always emit /
expect the TCP header, so a secure framing variant is required (e.g.
`EncodeFrameSecure` / a `Framing` parameter, or a `SecureConn` wrapper in the
client/router that strips/adds the header at the boundary). The AoE header
itself is unchanged.

### 6.3 What stdlib Go cannot do (flagged honestly)

- **OpenSSL store URIs / hardware keys**: `pkcs11:token=...;object=...`
  (YubiKey), TPM via tpm2-openssl (`handle:`/`object:` URIs), `TSS2 PRIVATE
  KEY` PEMs, private `OSSL_LIB_CTX` provider isolation. The C++ reference
  supports all of these; Go has no store-URI concept and no PKCS#11/TPM
  providers in stdlib.
  - Options: (a) **PEM files only** in the Go port (drop hardware keys,
    document the gap); (b) shell out to `openssl` for key material — ugly and
    adds an external dependency; (c) leave as a documented future extension.
  - Recommendation: **(a)**, PEM files only.
- **PSK mode**: see §4.2 — recommend deferring; stdlib exposes no usable
  TLS-PSK hook.
- **Legacy DHE-RSA-CBC cipher suites**: `crypto/tls` implements **no**
  finite-field DHE suites (no `TLS_DHE_RSA_WITH_*`, any variant). A TLS
  endpoint locked to one of those therefore shares no suite with Go and the
  handshake fails outright — not configurable around. Observed against a real
  TwinCAT notebook router (2026-12-29): its `:8016` endpoint accepts only
  `TLS_DHE_RSA_WITH_AES_256_CBC_SHA256` (0x006B, TLS 1.2) and rejects TLS 1.3,
  all ECDHE, all RSA-static and all GCM suites (probe matrix in §14, item 5).
  So a Go TLS **client** (router uplink dial) cannot reach such an endpoint.
  Inbound — the Go router as TLS **server** — is unaffected and is the proven
  interop path. Remediation is TwinCAT-side (enable modern suites on the
  router), not something the Go stack can work around.

### 6.4 Proposed Go shape (for discussion, not committed)

- `ads/tlsconnectinfo.go` — TlsConnectInfo encode/decode (pure bytes, fully
  unit-testable against the C++ layout).
- `client`: optional TLS dial — `Client.Connect` gains the ability to speak
  to a `:8016` endpoint with a `TlsConfig`-equivalent struct (mode, certFile,
  caFile, fingerprint, username, password, hostname); secure connections
  skip the TCP header and run the TlsConnectInfo exchange after the handshake.
- `router`: scope option B would add TLS uplink dials to other routers
  (`AddRoute` with TLS parameters), keeping the local listener plain.
- Connection sharing rules (§5 `Carries`) mirror in the client's connection
  cache if/when it pools connections.

## 7. Scope options (superseded by §10 — topology verified 2026-12-22)

> **Update:** the deep dive in §10 confirmed that TwinCAT Secure ADS is
> exclusively router-to-router — option **B** is the real TwinCAT feature;
> option A exists only as an AdsLib-standalone convenience (AdsLib embeds
> its own router, so its "client" TLS dial *is* a router↔router hop). The
> implementation roadmap in §13 is built around B; A is deferred to the
> optional S6.

- **A — client-side Secure ADS (recommended first)**: the Go `client` package
  dials a TLS endpoint (`:8016`) directly with TlsConfig-equivalent options.
  This is a direct port of what AdsLib does (TLS lives in the connection
  layer), it is testable against a real TwinCAT router and against the
  existing C++ harness, and it unblocks "Go client ↔ secured PLC" use cases.
- **B — router-to-router TLS**: the Go router dials other routers over TLS,
  mirroring the real TwinCAT deployment (apps unchanged, transport encrypted
  between routers). Larger surface: route configuration, per-route TLS
  settings, connection-sharing rules, unidirectional-route policy.
- **C — both**: A first, then B. (Recommended sequencing if both are wanted.)

Server-side TLS listener (Go `server` exposed directly on 8016) is **not**
part of either option — a Go server sits behind a router in every current
topology; revisit only if a direct-exposure use case appears.

## 8. Test plan (seed: GO-PORT-ANALYSIS.md §13 `TestTls`, 16 tests)

1. TlsConnectInfo encode/decode round-trip, byte-exact against the C++
   layout (fixed part + hostname overflow + credentials, all flag combos).
2. Response validation: missing FLAG_RESPONSE / FLAG_AMS_ALLOWED, error
   codes 1–4, extra trailing bytes discarded.
3. Fingerprint pinning: match / mismatch / malformed hex (ParseHex rules).
4. Handshake timeout and "connection closed by remote" paths.
5. Plain and secure connections coexist; a secure route never reuses a plain
   connection and vice versa (Carries rules).
6. SHARED_CA: cert accepted with CA pool, rejected without; no hostname check
   (IP-addressed target).
7. SELF_SIGNED: TLS verify off, fingerprint enforced post-handshake;
   credentials path (FLAG_ADD_REMOTE etc.) sets the right flags.
8. Interop (manual/CI-optional): Go client ↔ TwinCAT router with SSC and CA
   modes; Go client ↔ C++ `TlsSocket`-based test peer if one can be stood up.
9. Framing: secure frames carry no TCP header; mixed traffic on one router.

## 9. Open questions (answered 2026-12-22 — see §14 decisions log)

> 1. Scope → deep dive done (§10): topology verified router-to-router; the
>    §13 roadmap sequences the work (fingerprint first). 2. Hardware keys →
>    "plan to implement all, but the fingerprint is the first step, order
>    the other ones by difficulty"; stdlib limits documented in §13 S6.
>    3. PSK → planned last as the hardest item, research spike first
>    (§13 S5).

1. **Scope**: A (client-side), B (router-to-router), or C (A then B)?
2. **Hardware keys / store URIs**: accept "PEM files only" for the Go port
   (recommended), or is shelling out to openssl required?
3. **PSK mode**: defer (recommended) or research Go TLS-PSK feasibility?

---

# Part II — Router deep dive and implementation roadmap

Added 2026-12-22 after the §9 questions were answered: verify how the
original router really does Secure ADS (topology, all functions), then plan
the Go port in difficulty order, fingerprint first. **No code until this
plan is approved.**

## 10. Topology deep dive: where Secure ADS actually lives

### 10.1 The verified communication loop

The hypothesis from the scope discussion is confirmed by the official
documentation (TE1000 v1.2):

	[app / client] --plain (local)--> [router PC1] --TLS 8016--> [router PC2] --plain (local)--> [server / runtime]

- p. 7: "Hierfür wird eine mittels TLSv1.2 verschlüsselte Verbindung von
  einem TwinCAT Router zu einem anderen TwinCAT Router aufgebaut." — the
  TLS connection is built **from one TwinCAT router to another**.
- p. 9 (Limitierungen): "Secure ADS ist nur zwischen ADS Routern
  verfügbar." — Secure ADS is **only available between ADS routers**.
- p. 11 (Lokale Realisierung): "Secure ADS ist Bestandteil des ADS-Routers
  und wird auch hier konfiguriert. Der ADS Router baut eine verschlüsselte
  Verbindung zu einem anderen TwinCAT Router auf und stellt diese den
  Anwendungen bereit." — the router builds the encrypted connection and
  makes it available to the applications; the ADS applications themselves
  do **not** communicate encrypted, the encryption happens between the
  routers.
- p. 11 (Transparente Nachrüstung): routes are transport-independent and
  described in the router; switching a route to a Secure ADS connection
  encrypts the ADS traffic without recompiling any app.

Consequences:

1. The client↔router leg is always plain and local. In TwinCAT apps use the
   local AMS API; in our Go stack the client dials the router on
   127.0.0.1:48898 — plain, unchanged.
2. TLS terminates at both routers. Nothing in between — and nothing at the
   target — sees plaintext; but every local process on each device shares
   the connection (transport encryption, not end-to-end, §1).
3. There is no "client dials TLS directly" mode in TwinCAT itself.

### 10.2 Where AdsLib fits

AdsLib is a client library with an **embedded router**: `AmsRouter : Router`
(AmsRouter.h) keeps the route table (NetId → refcounted AmsConnection, lazy
dial, re-dial on drop). `AddRoute(netId, GatewayConfig)` connects straight to
the remote gateway — plain ADS to 48898, or Secure ADS to 8016 when the
GatewayConfig carries a TlsConfig ("unless its host contains another port").
So an AdsLib "route" **is** the router↔router leg: the library plays the
PC1-router role and TLS-dials the remote router (PC2). The apparent
"client-side TLS" of §7 option A is an artifact of AdsLib embedding the
router — in a deployment with a real router process (like our Go stack), the
secure hop belongs to the router.

### 10.3 Both directions of a secure route

A TwinCAT router both dials out and listens in:

- **Outbound (dialer):** our router connects to remote-router:8016, runs the
  TLS client handshake (§2), sends the TlsConnectInfo request, checks the
  response (FLAG_RESPONSE + FLAG_AMS_ALLOWED, error 0), then exchanges
  headerless AMS frames. Trust: SSC = fingerprint pin; CA = verify against
  the CA pool.
- **Inbound (listener):** the remote router connects to our :8016; we run
  the TLS server handshake (present our certificate), receive the peer's
  TlsConnectInfo request, authorize it, and answer with a response carrying
  FLAG_RESPONSE | FLAG_AMS_ALLOWED (§3). TwinCAT authorizes against
  StaticRoutes.xml server entries (§4); the registry key
  DisableAdsTlsListening switches the listener off entirely.

The vendored reference contains a complete **server-side** implementation to
mirror: `AdsLibUnitTest/main.cpp` `FakeTarget` (~lines 1060–1470) plays a
TwinCAT target for a single connection — runtime-generated ECDSA P-256
certificate (CN=name, validity 2020–2099, basicConstraints, cert+key in one
PEM, SHA-256 lowercase-hex fingerprint), TLS 1.2 only ("like TwinCAT, we
speak exactly one TLS version"), and:

- CA mode: `SSL_VERIFY_PEER | SSL_VERIFY_FAIL_IF_NO_PEER_CERT` against the
  configured CA;
- self-signed mode: client cert requested but **not verified** ("like TwinCAT
  with self-signed certificates, we ask for one without a way to verify
  it");
- TlsConnectInfo parsed byte-by-byte independently of the client code
  (length check `64 + hostnameRest + userLen + pwdLen == totalLen`, else
  "bad TlsConnectInfo"), response built with version 1, a target NetId, the
  hostname (NUL-terminated, overflow after the fixed part), and
  error/flag knobs; on error or missing FLAG_AMS_ALLOWED the connection is
  closed without serving AMS;
- over TLS only the 32-byte AoE header precedes the payload (no 6-byte TCP
  header); plain connections keep the TCP header and validate
  `Le32(tcpHeader[2]) == 32 + payloadLen`;
- it answers READ_STATE (result + ADS state + device state) and refuses
  everything else with ADSERR_DEVICE_SRVNOTSUPP.

`FakeTarget` is also a ready-made interop peer: a C++ server speaking the
secure protocol can test our Go client/router, and vice versa.

### 10.4 Consequences for the Go stack

- The Go `client` package stays plain to the local router — **no change**.
  A direct-secure client mode (§7 A) would only serve router-less tooling;
  deferred as optional S6.
- The Go **router** gains the whole Secure ADS surface: per-route TLS dial
  (outbound), a TLS listener on 8016 (inbound), the TlsConnectInfo codec,
  headerless framing, and config.
- The Go **server** is unchanged — it sits behind a router in every topology
  (§7 note).
- Interop tests: Go router ↔ Go router (both directions), Go ↔ a C++
  `FakeTarget`-style peer, and (manually) against a real TwinCAT router.

## 11. Function inventory (what "all the functions" covers)

### 11.1 TwinCAT router side (TE1000)

1. Per-route transport choice: plain (TCP 48898) vs secure (TCP 8016);
   secure routes shown with a lock icon in the route overview and the XAE
   target selector.
2. SSC (self-signed certificates) — default since 4024.0: cert generated at
   first start (CE: `TcSelfSigned.xml`), validity 2000-01-01..2061-01-01
   (deliberately over-long so wrong clocks don't break comms), fingerprint
   in the About TwinCAT dialog; route setup offers a "Compare with" field
   (green/red); the target accepts the route only with a valid system login
   with admin rights (credentials transmitted encrypted); CE + 4024.5 always
   writes the hostname into StaticRoutes.xml even when an IP was chosen.
3. PSK — server-side StaticRoutes.xml entries
   `<Server><Tls><Psk><Identity>…</Identity><Pwd>…</Pwd></Psk>…</Tls></Server>`,
   plaintext, no expiry, person-bound; applied on router re-init
   (RUN→CONFIG / CONFIG→CONFIG); **not exposed by the AdsLib client API at
   all**.
4. CA — server-side entries `<Server><Tls IgnoreCn="true"><Ca>…</Ca><Cert>…</Cert><Key>…</Key><KeyPwd>…</KeyPwd></Tls></Server>`;
   X.509 via OpenSSL; .der and .pem supported; the cert CommonName must
   equal the connection name unless `IgnoreCn="true"`; both sides holding
   certs of a shared CA need no further info to create the route.
5. Remote user credentials (route dialog "User: / Password:") — used to
   authorize adding a secure route (SSC mode, item 2); the wire counterpart
   is the TlsConnectInfo username/password + FLAG_ADD_REMOTE (§3).
6. IgnoreCn option — CA-mode XML attribute; wire counterpart FLAG_IGNORE_CN.
7. Unidirectional routes (`<Route Unidirectional="true"><Flags>128`): a
   system can refuse ADS *requests* over a route (XAE→XAR use case);
   generalizes per-route access control.
8. Listener/transport switches: registry DisableAdsTcpListening (no 48898),
   DisableAdsTlsListening (no 8016), DisableAdsDiscovery (no UDP 48899);
   StaticRoutes.xml `SecureOnly="True"` (port stays open, no ADS traffic
   allowed over it).
9. Failed secure connections are logged to the Windows event log.
10. TLS version policy: 1.2 by default, 1.3 if configured, never both.

### 11.2 AdsLib client side (code, third_party/ADS @ 113.0.39-1)

1. `TlsConfig` — Mode NONE / SHARED_CA / SELF_SIGNED; certFile (our cert +
   chain + key in one PEM, **or** an OpenSSL store URI for hardware keys:
   `pkcs11:…`, `handle:`/`object:` TPM, TSS2; loaded into a private
   OSSL_LIB_CTX, never process-wide; no passphrase/PIN prompts); caFile;
   fingerprint (SHA-256 hex of the target cert); username/password
   (SELF_SIGNED, optional — the target then adds a route for our cert);
   hostname (announced, default our hostname); `Validate()` rules per mode.
2. `TlsSocket` — connectTmms (default 20000) covers TCP connect + TLS
   handshake + TlsConnectInfo exchange; non-blocking handshake loop with
   deadline; custom BIO (MSG_NOSIGNAL); SHARED_CA = SSL_VERIFY_PEER + caFile,
   **no hostname check** (targets are IP-addressed; "the CA makes sure we
   talk to one of ours"); SELF_SIGNED = SSL_VERIFY_NONE + post-handshake
   SHA-256 fingerprint pin (CheckFingerprint, exact compare); ParseHex (any
   case, ignores ':' and ' ', even nibbles); SSL mutex + write mutex for
   thread safety; close_notify on shutdown.
3. `TlsConnectInfo` — the 64-byte fixed + variable wire format, 9 flags,
   5 error codes (§3); client sends first, target answers; the response
   requires FLAG_RESPONSE and FLAG_AMS_ALLOWED ("like the TwinCAT router, we
   need the target's permission").
4. Framing — over TLS the 6-byte AMS/TCP header is gone; only the 32-byte
   AoE header precedes the payload (AmsSocket.h: "Everything Secure ADS does
   differently is virtual").
5. `GatewayConfig{host, connectTmms, tls}`; `AmsRouter::AddRoute(netId,
   GatewayConfig)` (secure ⇒ 8016 unless the host carries a port);
   deprecated plain `AddRoute(netId, IpV4)`.
6. `AmsConnection::Carries(TlsConfig)` — connection sharing: plain shares
   with plain only; secure needs the same certificate + same trust + same
   hostname; credentials only matter while connecting.
7. C API — `AdsAddRouteEx` / `AdsAddRouteSharedCa` /
   `AdsAddRouteSelfSigned` / `AdsDelRoute` / `AdsSetLocalAddress` (secure
   variants default TCP 8016) / `GetRemoteFingerprint` / `AddRemoteRoute` /
   `GetRemoteAddress`; errors ADSERR_CLIENT_INVALIDPARM (incomplete TLS
   settings) and ADSERR_DEVICE_SRVNOTSUPP (build without TLS support).

### 11.3 TwinCAT-only (no AdsLib counterpart — router features)

PSK mode; the IgnoreCn configuration surface (the wire flag FLAG_IGNORE_CN
exists, but TlsConfig has no field); unidirectional routes; the registry
switches and SecureOnly; server-side cert/PSK/CA configuration
(StaticRoutes.xml / TcConfig); event logging. These are exactly the pieces
the Go port must design on the router side — they have no client-library
reference beyond the wire flags.

## 12. Config design (config.json ↔ TwinCAT XML)

### 12.1 Naming investigation (resolved 2026-12-22, user request)

The user asked to investigate the naming in the C++ reference and adapt the
config design to it before implementing. Findings:

- **The C++ library has no router-side file-config naming at all** — AdsLib
  is client-only and configures TLS programmatically: `TlsConfig`,
  `GatewayConfig`, `AdsAddRouteSharedCa`/`AdsAddRouteSelfSigned`,
  `AmsRouter::AddRoute(netId, GatewayConfig)`. No StaticRoutes.xml/TcConfig
  parsing anywhere in the vendored repo (verified by grep).
- **AdsTool** (the repo's route-management CLI) uses client-side flag
  naming: `--tls-gw` (secure gateway, port 8016), `--tls-ca=<file>`,
  `--tls-cert=<file>`, `--tls-fingerprint=<sha256>`, and
  `--tls-credentials=<file>` — a file with `username=<user>` /
  `password=<password>` lines "like for mount.cifs", used to authorize
  adding a route for `--tls-cert` on the target.
- **TE1000 is therefore the authoritative router-side naming** (§5.2, §6):
  the StaticRoutes.xml document is a `TcConfig` whose `<RemoteConnections>`
  element contains **both** `<Route>` entries (outbound: Name/Address/NetId/
  Type/Flags/Unidirectional/Tls) **and** `<Server>` entries (inbound
  authorization: `<Tls>` with `<Psk><Identity><Pwd>` or
  `IgnoreCn`/`Ca`/`Cert`/`Key`/`KeyPwd`) as **siblings**. Server entries are
  used for PSK and customer-certificate modes; when a concrete route is set
  up, the Server entries are checked for authorization, and on success a
  normal route is created. SSC route-adds are authorized by a system login
  with admin rights (no Server entry needed).

**Adaptation**: our config.json already uses `RemoteConnections` for
outbound routes (= TwinCAT's `<Route>` entries), so the inbound section is
named **`Servers`** — TwinCAT's own element name — as a sibling array of
`RemoteConnections` under `AmsRouter`, mirroring the sibling relationship
inside TwinCAT's `<RemoteConnections>`. This supersedes the earlier
`TlsServers` proposal (the user asked to adapt to the reference naming).
Server entries nest their TLS fields under a `Tls` object, mirroring
`<Server><Tls>…</Tls></Server>`.

**Update (2026-12-29)**: the shipped config did not get a `Servers` array.
Inbound TLS identity + accepted credentials folded under `AmsRouter.Tls`
(one `TlsConnConfig` for the listener); outbound route TLS stays under
`RemoteConnections[].Tls`. The `Servers` naming decision is superseded by
the implementation (§12.2, §14 item 3).

### 12.2 Shipped schema (reconciled 2026-12-29)

The 2026-12-22 proposal put inbound authorization in a top-level `Servers`
array; it was never implemented as named. The shipped config
(`router/config.go`) folds inbound identity + accepted credentials under
`AmsRouter.Tls` (one `TlsConnConfig` for the listener) and keeps outbound
route TLS under `RemoteConnections[].Tls`:

    {
      "AmsRouter": {
        "Name": "…", "NetId": "…", "TcpPort": 48898,
        "TlsPort": 8016,                          // inbound secure listener
        "Tls": {                                  // inbound listener identity
          "Mode": "SelfSigned",                   // SelfSigned | SharedCA
          "Fingerprint": "9e:…",                  // SelfSigned: peer cert SHA-256
          "CertFile": "router.pem", "KeyFile": "router.key",
          "CaFile": "ca.pem",                     // SharedCA: CA pool
          "IgnoreCn": false,                      // skip CN check (S3)
          "AllowedUsers": [                       // inbound route-add auth (S4);
            { "Username": "Admin", "Password": "…" } ]
        },                                        // authoritative, else the pair
        "RemoteConnections": [
          { "Name": "RemoteSystem1", "Address": "RemoteSystem1",
            "NetId": "192.168.1.21.1.1", "Type": "TCP_IP",
            "Tls": {                              // outbound route TLS; absent = plain
              "Mode": "SelfSigned", "Fingerprint": "9e:…",
              "CertFile": "client.pem", "CaFile": "ca.pem",
              "IgnoreCn": false,
              "Username": "Admin", "Password": "…", // route-add credentials (S4)
              "Hostname": ""                       // announced name, default ours
            }
          }
        ]
      }
    }

A per-route `DialTimeoutMs` knob (a364c6f) was added and removed on
2026-12-29 — an unofficial extension with no TwinCAT counterpart; the
router config carries no field that departs from the reference naming.
The dial bound is the fixed 10 s constant in `router/route.go`, and the
bounded TLS connect-info exchange from that commit stays.

Dropped from the proposal: the `Servers` array, `KeyPwd`, and `Psk` (PSK is
a decided gap, §13 S5). Inbound credentials are only checked when the peer
sets FLAG_FORCE_PWD_CHECK (§3); comparisons are constant-time. Secure routes
default to port 8016 when `Address` carries no port (same rule as AdsLib's
GatewayConfig); plain routes keep 48898. Validation mirrors
`TlsConfig::Validate()` (mode-specific required fields, fingerprint hex
rules, §3) — see `router/config.go` `validate()`.

### 12.3 Mapping table

| TwinCAT (TE1000 / StaticRoutes.xml / TcConfig) | Go config.json |
|---|---|
| Route with TLS flag (route dialog / router config) | `RemoteConnections[].Tls` |
| SSC mode + fingerprint "Compare with" | `Tls.Mode=SelfSigned` + `Tls.Fingerprint` |
| CA mode (`<Ca><Cert><Key><KeyPwd>`) | `Tls.Mode=SharedCA` + `CaFile`/`CertFile`(+`KeyFile`) |
| Inbound `<Server>` authorization section | `AmsRouter.Tls` (identity) + `AmsRouter.Tls.AllowedUsers` (creds) — no `Servers` array (§12.2) |
| `IgnoreCn="true"` | `Tls.IgnoreCn` (out) / `AmsRouter.Tls.IgnoreCn` (in) |
| Route-dialog User/Password (SSC route add) | `Tls.Username`/`Password` (out), `AmsRouter.Tls.AllowedUsers` (in) |
| `<Server><Tls><Psk><Identity><Pwd>` (TcConfig) | not implemented — decided gap (§13 S5) |
| TcSelfSigned.xml (CE self-signed cert) | n/a — Go router loads/generates its own cert |
| `SecureOnly="True"` | not implemented — future flag (S6) |
| DisableAds*Listening registry keys | not implemented — future config toggles (S6) |

## 13. Implementation roadmap (difficulty-ordered, fingerprint first)

User decision (2026-12-22): implement **all** options; fingerprint (SSC) is
the first step; the rest ordered by implementation difficulty.

Status (2026-12-29): **S1–S4 implemented** (commits f4cfb0e, e2a1fde,
198f629 — 2026-12-23; secure e2e tests 2590181 — 2026-12-24; real-PLC
verification 78915f1 — 2026-12-29, §14 item 5). **S5 decided gap**
(2026-12-23, see its decision note). **S6 not started** — tracked in
`roadmap.md` ("Secure ADS — full-support gap list").

### S1 — Secure transport core + SSC/fingerprint (first step) — done

Goal: a working secure router↔router link in TwinCAT's default mode,
Go↔Go and Go↔TwinCAT.

- `ads` package: TlsConnectInfo encode/decode (64B fixed + overflow +
  credentials, all flags/error codes, §3); fingerprint helpers (ParseHex +
  SHA-256 compare, §3); headerless frame helpers for secure conns.
- `router`: Go `TlsConfig` type (Mode/Fingerprint/CertFile/CaFile/IgnoreCn/
  Username/Password/Hostname + Validate); `route.dial()` TLS path
  (tls.Client + Handshake, then the TlsConnectInfo request/response; port
  8016 default for secure routes); `amsConn` secure framing (no TCP header);
  inbound TLS listener on TlsPort (server-side TlsConnectInfo: parse,
  authorize per mode, answer FLAG_RESPONSE|FLAG_AMS_ALLOWED, FakeTarget
  semantics); config.json `Tls` block + `TlsPort` + validation.
- SSC trust: client side = InsecureSkipVerify (or custom VerifyPeer) +
  post-handshake fingerprint pin; server side = present the configured
  cert, request the peer cert without chain verification (FakeTarget
  self-signed semantics).
- Tests: codec unit tests byte-exact against the C++ layout; Go↔Go secure
  router-to-router integration (both directions); framing test (secure
  frames carry no TCP header); fingerprint match/mismatch/malformed.
- Difficulty: medium. TLS itself is stdlib-easy; the surface is codec +
  framing + listener + config.

### S2 — CA (SharedCA) mode — done

- Client side: RootCAs pool from CaFile, client cert+key from CertFile via
  `tls.X509KeyPair`, **no hostname check** (targets are IP-addressed; "the
  CA makes sure we talk to one of ours").
- Server side: verify the peer against the CA pool, FAIL_IF_NO_PEER_CERT
  (FakeTarget CA semantics).
- Config: CaFile/CertFile/KeyFile/KeyPwd fields; openssl generation docs
  (§4.3) for test fixtures.
- Tests: accepted with the CA pool, rejected without; client cert required
  and verified.
- Difficulty: low (incremental over S1, pure crypto/tls configuration).

### S3 — IgnoreCn option — done

- Config field on both sides; client side: skip CN/hostname verification
  while still verifying the chain (CA mode); wire: set FLAG_IGNORE_CN.
- Server side: accept peer certs whose CN doesn't match the connection name
  (the TwinCAT semantic of the XML attribute).
- Tests: CN mismatch accepted with IgnoreCn, rejected without.
- Difficulty: trivial (incremental over S2).

### S4 — Remote user credentials + route-add authorization — done

- Outbound: TlsConnectInfo username/password + flags FLAG_ADD_REMOTE |
  FLAG_IP_ADDR | FLAG_IGNORE_CN | FLAG_FORCE_PWD_CHECK (the AdsLib
  SELF_SIGNED with-username rule, §3); the target then stores a concrete
  route for our cert (TwinCAT behavior).
- Inbound: validate credentials against `AmsRouter.Tls.AllowedUsers` (the
  "User:Admin Password:*****" route-add flow); wrong/missing creds →
  TlsConnectInfo error 4 ("unknown user or wrong password") and refusal.
- Config: Username/Password (out), AllowedUsers (in). Note: under the
  stdlib-only rule this means plaintext storage in config + constant-time
  compare — the same exposure as TwinCAT's plaintext PSK/pwd fields
  (§4.2); documented, user-accepted.
- Tests: creds accepted/rejected; wire flags exact; error-code-4 path.
- Difficulty: medium (the wire flags are easy; the authorization policy is
  the design work).

### S5 — PSK (hardest, last; research spike first) — decided gap (2026-12-23)

- **Unknown wire behavior**: TE1000 documents PSK configuration but not the
  TLS negotiation; AdsLib implements no PSK client (zero PSK matches in the
  whole repo). Whether TwinCAT uses TLS-PSK cipher suites (RFC 4279) or
  something else is not established by our sources.
- **Go stdlib gap**: crypto/tls supports no external PSK (no API to set
  identities/keys; TLS 1.3 resumption PSK is internal only). A faithful
  PSK implementation needs either a hand-rolled TLS stack
  (disproportionate) or a dependency exception (conflicts with the
  stdlib-only rule).
- Plan: spike first — verify TwinCAT's PSK handshake (capture, or Beckhoff
  docs/forum), then decide: (a) dependency exception for a TLS-PSK-capable
  library, (b) document PSK as a known gap, or (c) drop. User decision
  required before coding — this is why PSK is last.
- Difficulty: high/unknown — the only phase that may not be implementable
  under current constraints.
- **DECISION (2026-12-23): resolve as (b) — document PSK as a known gap.**
  Rationale: (1) the vendored C++ reference implements no PSK client
  (zero matches; §4.2 "not implemented by the C++ reference client"), so
  PSK is outside the "all functions of the C++ server" scope this port
  targets; (2) Go `crypto/tls` exposes no external-PSK hook, so a faithful
  implementation would need a dependency exception that conflicts with the
  stdlib-only rule; (3) TwinCAT's PSK wire behaviour is unestablished, so a
  spike could not converge without hardware/Beckhoff access. PSK therefore
  stays unimplemented and is recorded here as an explicit, accepted gap.
  Revisit only if a TLS-PSK-capable dependency is sanctioned or a concrete
  TwinCAT PSK interop requirement appears.

### S6 — Optional extras (AdsLib parity + router ops) — not started

- Client-direct secure mode (§7 A): the Go `client` dials a remote TLS
  endpoint directly — only for router-less tooling/tests (AdsLib-standalone
  parity); not part of TwinCAT's architecture (§10.1).
- Unidirectional routes (Flags=128): refuse inbound ADS requests over a
  route (XAE→XAR pattern).
- SecureOnly listener flag; Disable*-listening config toggles; event-log
  style logging of failed secure connections.
- Hardware keys (pkcs11/TPM store URIs): impossible in stdlib-only Go (§6);
  PEM-files-only stands unless a dependency exception is made.

### Sequencing summary

	S1 core+SSC → S2 CA → S3 IgnoreCn → S4 credentials → S5 PSK (spike → decision) → S6 optional extras

Each phase: implement + unit/integration tests + update this spec's status,
then commit as its own slice (ask before committing, per standing rules).
S1–S4 need no new dependencies; S5/S6 may.

## 14. Decisions log (2026-12-22)

1. **Topology**: verified — Secure ADS is router↔router only (§10.1); the
   Go client stays plain to the local router; the router gains the secure
   surface. (User hypothesis confirmed against TE1000 + AdsLib.)
2. **Trust modes**: implement all; SSC/fingerprint first, remainder ordered
   by implementation difficulty (§13).
3. **Naming**: resolved 2026-12-22 by investigation (§12.1) — the C++
   reference is client-only (no router-side config naming; AdsTool uses
   `--tls-*` flags), so TE1000 governs: TwinCAT's `<RemoteConnections>`
   holds `<Route>` + `<Server>` siblings. The inbound section is named
   **`Servers`** (TwinCAT's element name), entries nest TLS fields under
   `Tls` mirroring `<Server><Tls>`. Supersedes the `TlsServers` proposal.
   — **Amended 2026-12-29:** the implementation did not get a `Servers`
   array; inbound identity + `AllowedUsers` folded under
   `AmsRouter.Tls` (§12.2). Superseded by the shipped shape.
4. **PSK**: research spike before any code; may end as a documented gap
   (§13 S5). — **Resolved 2026-12-23: documented as a known gap, not
   implemented.** The C++ reference has no PSK client (out of the port's
   scope), stdlib `crypto/tls` has no external-PSK hook, and TwinCAT's PSK
   wire behaviour is unestablished. See §13 S5 decision note.
5. **Real-PLC Secure ADS verification (2026-12-29)** — Go stack checked
   against a live TwinCAT PLC (NetId `192.168.56.1.1.1`, AMS 851) reached
   through the notebook router:
   - **Inbound interop PROVEN** (primary compatibility proof): a genuine
     Beckhoff TLS client — vendored `adstool` rebuilt with `-DBHF_ADS_TLS` —
     completed the full Secure ADS handshake and data path against the Go
     router TLS server (`:8016`, SSC/fingerprint), tunneled to the real PLC:
     `plc read-symbol MAIN.byByte` → `44`, `plc state` → `5`.
   - **Outbound cipher limitation** (Go router as TLS *client* → notebook
     router): the endpoint negotiates **only** `TLS_DHE_RSA_WITH_AES_256_CBC_SHA256`
     (0x006B); Go's `crypto/tls` has no DHE suites (§6.3), so no suite is in
     common and the uplink dial can never succeed against it. Known
     limitation, not a Go-stack defect. Probe matrix (openssl 3.5,
     `192.168.0.8:8016`):

     | Offered (openssl `-cipher`) | Result |
     |---|---|
     | DHE-RSA-AES256-SHA256 (0x006B) | **ACCEPT** — negotiated, TLS 1.2 |
     | DHE-RSA-AES256-SHA (0x0039), DHE-RSA-AES128-SHA (0x0033) | reject, alert 40 |
     | RSA-CBC AES256/128 (0x0035 / 0x002F) | reject |
     | RSA-GCM AES256/128 (0x009D / 0x009C) | reject |
     | ECDHE-RSA CBC/GCM/CHACHA (0xC014/0xC013/0xC030/0xC02F/0xCCA8) | reject |
     | TLS 1.3 (`-tls1_3`) | reject |

   - **PSK** stays a documented gap (item 4).
6. **Doc refresh + config reconciliation (2026-12-29)** — re-fetched the
   current Beckhoff Infosys Secure ADS pages: content-identical to TE1000
   v1.2, so no re-research was needed. Reconciled this spec with the
   shipped state: status header + §13 intro/phase statuses, §12.2 shipped
   config schema (inbound under `AmsRouter.Tls`, no `Servers` array),
   §12.3 mapping table. Also removed the per-route `DialTimeoutMs` config
   knob (added a364c6f, removed a8f687a — same day): unofficial
   extension, no TwinCAT counterpart; the dial bound is the fixed 10 s
   constant and the bounded TLS connect-info exchange stays.