# Integration coverage matrix

Goal: prove 100% wire compatibility with the original Beckhoff AdsLib by
exercising every AdsLib client API path against the Go stack with the real
C++ client (vendored `internal/third_party/ADS`, built by the harness `build.sh`
scripts). Status legend: ✅ proven · 🚧 in progress · ☐ gap.

Evidence columns name the test (and file) that proves the path with the
C++ client. Go-only tests are noted but do NOT count as Beckhoff proof.

## 1. C API (AdsLib.h)

| AdsLib entry point | Evidence | Status |
|---|---|---|
| AdsSyncReadReqEx2 (0xF003/4/5) | server_client.cpp via TestCppClientThroughGoServer | ✅ |
| AdsSyncReadDeviceInfoReqEx | server_client.cpp, tls_client.cpp | ✅ |
| AdsSyncReadStateReqEx | server_client.cpp, adstool `state` | ✅ |
| AdsSyncReadWriteReqEx2 (atomic RW) | server_client.cpp (0xF004/0xF005) | ✅ |
| AdsSyncWriteReqEx | server_client.cpp | ✅ |
| AdsSyncWriteControlReqEx (STOP/RUN) | server_client.cpp, adstool `state` | ✅ |
| AdsSyncAddDeviceNotificationReqEx | server_client.cpp (ONCHA + SERVERCYCLE, DINT; raw index group 0x4040; unknown group → 0x0702) | ✅ |
| AdsSyncDelDeviceNotificationReqEx | server_client.cpp (incl. bogus-handle error) | ✅ |
| AdsSyncGetTimeoutEx / SetTimeout | variable_client.cpp (Get/SetTimeout round-trip) | ✅ |
| AdsAddRoute / AdsAddRouteEx | client.cpp via router (TestCppClientThroughRouter) | ✅ |
| AdsAddRouteSelfSigned / SelfSigned + SharedCa C wrappers | tls_client.cpp via GatewayConfig/AddLocalRoute | ✅ |
| AdsDelRoute | AdsDevice destructor (tls_client), adstool | ✅ |
| AdsSetLocalAddress | TwinCAT router-side only | n/a |
| AddLocalRoute / DelLocalRoute (GatewayConfig) | tls_client.cpp (TestCppSecureRouteEndToEnd) | ✅ |
| AddRemoteRoute | adstool addroute (addroute_test.go, route-then-read) | ✅ |
| GetRemoteAddress / GetRemoteFingerprint | adstool netid / fingerprint vs ads-router binary (routerbin_test.go; fingerprint negative: no tag → clean error); Go client mirror `LocalAddress` (client/client_test.go, Go-only) | ✅ |

## 2. C++ high-level APIs

| AdsLib API | Evidence | Status |
|---|---|---|
| AdsDevice ctor(GatewayConfig, netId, port) | tls_client.cpp | ✅ |
| AdsDevice::GetDeviceInfo | tls_client.cpp (name+version) | ✅ |
| AdsDevice::GetHandle(name) | tls_client.cpp, adstool `var` | ✅ |
| AdsDevice::GetHandle(offset) | via adstool `raw`/`var` group/offset paths | ✅ |
| AdsDevice::GetHandle(notification) | variable_client.cpp (AdsNotification OO ctor) | ✅ |
| AdsDevice::OpenFile / CloseFile | adstool `file` (AdsFile uses OpenFile) | ✅ |
| AdsDevice::GetState | tls_client.cpp (ads=5 dev=0) | ✅ |
| AdsDevice::SetState | adstool `state`/`sysserv` WRITE_CONTROL paths | ✅ |
| AdsDevice::ReadReqEx2 / WriteReqEx | tls_client.cpp, adstool `var` | ✅ |
| AdsDevice::ReadWriteReqEx2 | tls_client.cpp (read MAIN.nCounter by name) | ✅ |
| AdsDevice::DeleteSymbolHandle (0xF006) | server_client.cpp | ✅ |
| AdsDevice::DeleteNotificationHandle | variable_client.cpp (OO RAII teardown) | ✅ |
| AdsVariable\<T\> (typed R/W by name & group/offset) | variable_client.cpp (DINT/BOOL by name + 0xF005 handle) | ✅ |
| SymbolAccess (FetchSymbolEntries 0xF00B/0xF00C, Read/Write by name) | adstool `plc show-symbols/read-symbol/write-symbol` | ✅ |
| AdsFile (Read/Write/Delete/Find/Rename) | adstool `file write/read/delete/find/rename/append` | ✅ |
| SysServAccess::Reconfig | adstool `sysserv reconfig`; Go client mirror `client.Reconfig` (integration/client/reconfig_test.go, Go-only) | ✅ |
| AdsNotification (OOI class, AdsNotificationOOI.h) | variable_client.cpp (ONCHA push, DINT, RAII) | ✅ |
| RouterAccess::PciScan | adstool/tierc_test.go (synthetic: "PCI devices found: 0", exit 0); Go client mirror `PciScan` (client/tierc_test.go, integration/client/tierbc_test.go, Go-only) | ✅ (stub) |
| LicenseAccess (ShowOnlineInfo/PlatformId/SystemId/VolumeNo) | adstool/tierb_test.go (zero/empty stub: exit 0, no licenses); Go client mirror `License*` (client/license_test.go, integration/client/tierbc_test.go, Go-only) | ✅ (stub) |
| RegistryAccess (Enumerate/Export/Import/Verify) | adstool/tierb_test.go (in-memory store: import/export round trip); Go client mirror `EnumerateRegistry`/`ExportRegistry`/`ImportRegistry`/`VerifyRegFile` (client/registry_test.go, integration/client/registry_test.go, Go-only) | ✅ |
| RTimeAccess (SetSharedCores/ShowLatency) | adstool/tierb_test.go (synthetic latency + shared cores); Go client mirror `ReadRTimeCpuSettings`/`ReadRTimeLatency`/`SetSharedCores` (client/rtime_test.go, integration/client/tierbc_test.go, Go-only) | ✅ |
| ECatAccess (ListECatMasters/ListSlaves/ReadSlaves) | adstool/tierc_test.go (synthetic: zero counts, empty lists, exit 0); Go client mirror `ListECatMasters`/`ReadECatSlaves` (client/ecat_test.go, integration/client/tierbc_test.go, Go-only) | ✅ (stub) |
| MasterDcStatAccess (Activate/Deactivate/Clear/Print) | adstool/tierc_test.go (synthetic: commands exit 0, zeroed stat table); Go client mirror `ReadDcStat`/`DcStatCommand` (client/tierc_test.go, integration/client/tierbc_test.go, Go-only) | ✅ (stub) |

## 3. Data types via the C++ client against the Go server

| Type | Evidence | Status |
|---|---|---|
| DINT/INT32 | server_client.cpp (read/write/RW by name+handle) | ✅ |
| BOOL | server_client.cpp | ✅ |
| WORD | server_client.cpp (read-only symbol, write→0x0723) | ✅ |
| BIGTYPE (exact-size rule, 0x070B) | server_client.cpp | ✅ |
| STRING (read/write by name+handle, full-buffer overwrite) | server_client.cpp | ✅ |
| WSTRING (UTF-16LE round trip) | server_client.cpp | ✅ |
| Notification push: DINT | server_client.cpp (ONCHA + SERVERCYCLE) | ✅ |
| Notification push: STRING | server_client.cpp (ONCHA) | ✅ |
| Notification push: BIGTYPE | server_client.cpp (ONCHA) | ✅ |
| Notification: raw index group (0x4040) | server_client.cpp (cycle pushes; ONCHA silent on unchanging value) | ✅ |

Wire-format note: both sides treat PLC strings as fixed-size NUL-terminated
buffers with no length header (`ads/plcstring.go`; AdsLib
`SymbolAccess.cpp` "strings are just an array of random bytes ... overwrite
the entire array"). Formats are compatible.

## 4. adstool commands (E2E, internal/integration/adstool + internal/integration/server)

| Command | AdsLib backend | Status |
|---|---|---|
| state / var / raw | C API + AdsDevice | ✅ |
| plc (show-symbols, read/write-symbol) | SymbolAccess | ✅ |
| sysserv reconfig | SysServAccess | ✅ |
| file (write/read/delete/find/rename/append) | AdsFile | ✅ |
| startprocess | 0x500 path | ✅ |
| netid / addroute / help / version | routing | ✅ |
| registry / license / rtime | adstool/tierb_test.go (stub/synthetic services: exit 0) | ✅ |
| ecat / dcdiag / pciscan | adstool/tierc_test.go (synthetic Tier C services: exit 0) | ✅ |

## 5. Routing / transport

| Area | Evidence | Status |
|---|---|---|
| Plain route through router to mock + Go server | cpp_client_test.go, cpp_adstool_test.go | ✅ |
| Secure ADS S1–S4 (TLS), C++ client ↔ Go router | cpp_tls_test.go (self-signed, fingerprint pinning, credentials) | ✅ |
| Secure ADS Go ↔ Go | router/tls_test.go | ✅ |
| Missing route, concurrent clients, OOM guard, resync | router tests | ✅ |
| Client port allocation 30000–30127 | AdsPortOpenEx paths | ✅ |
| UDP broadcast discovery (cmd/ads-router binary) | routerbin_test.go (TestAdsRouterBinaryDiscovery: Go unicast + 255.255.255.255 broadcast probes, adstool netid) | ✅ |

Wire note: AdsLib's `UdpSocket` never sets `SO_BROADCAST`, so adstool's
`sendto` to 255.255.255.255 fails with EPERM on Linux — its discovery is
unicast-oriented by design (hostname/IP targets). The broadcast leg is
proven by the Go sender in TestAdsRouterBinaryDiscovery.

## 6. Open items (fill order)

1. ~~AdsNotification OO class + AdsVariable\<T\> + GetTimeout/SetTimeout~~ —
   done 2026-12-30: variable_client.cpp + TestCppVariableClientOOThroughGoServer.
2. ~~Negative tests: TwinCAT-only services~~ — done 2026-12-30 as negative
   tests, superseded 2026-12-31: Tier C serves ecat/dc-diag/pciscan and the
   reserved index groups as synthetic empty I/O (zero reads, no-op writes);
   positive E2E in adstool/tierc_test.go. registry/license/rtime are Tier B,
   proven by adstool/tierb_test.go.
3. ~~cmd/ads-router UDP broadcast discovery E2E~~ — done 2026-12-30:
   TestAdsRouterBinaryDiscovery (real binary from JSON config; Go unicast +
   broadcast probes + adstool netid/fingerprint). All open items closed.