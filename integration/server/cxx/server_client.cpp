// SPDX-License-Identifier: MIT
//
// server_client — drives the **original C++ AdsLib** against the **Go AMS
// server** through the Go router.
//
// Topology (the production shape — the Go router replaces the Windows AMS
// router; the vendored ADS repo has no router or server of its own, AdsLib
// is client-only):
//
//   server_client ──(route: routerNetId -> 127.0.0.1)──> Go router (:48898)
//                                                               │
//                                                               │ local port 851
//                                                               v
//                                                       Go server (Register/Serve)
//
// The client adds a client-side route for the router's *own* NetId (so
// AdsLib has a connection to send over) and then addresses the Go server's
// registered port directly — no Go-side route is needed because the port is
// local to the router (router dispatch: resolveTarget -> dispatchLocal).
//
// The symbol layout the checks assume is created by the Go harness
// (integration/server/cpp_server_test.go, mirroring server testServer):
// handle 1 MAIN.nCounter (DINT, writable, 42), handle 2 MAIN.byFlag (BOOL,
// writable, true), handle 3 MAIN.roConst (WORD, read-only, 0x0102). Keep
// the two in sync.
//
// Usage:
//
//	server_client <router-netid> <router-ip[:port]> [server-port]
//	              [expected-device-name] [expect-first-err]
//
// Negative mode: when expect-first-err is given (hex, e.g. 0x0507), the
// first request (READ_DEVICE_INFO) must fail with exactly that code and the
// rest of the checks are skipped.
//
// Exit codes: 0 on success, 1 on any failure, 2 on bad usage.

#include "AdsLib.h"
#include "AdsDef.h" // make_AmsNetId, ADSERR_*/ROUTERERR_* codes

#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>

namespace {

// AMS index groups used by the checks (AdsDef.h: ADSIGRP_*; the Go server
// serves exactly these — server/handler.go).
constexpr uint32_t kIdxGrpSymHndByName = 0xF003; // READ_WRITE: name -> handle
constexpr uint32_t kIdxGrpSymValByName = 0xF004; // READ_WRITE: name -> value
constexpr uint32_t kIdxGrpSymValByHnd = 0xF005;  // READ/WRITE/READ_WRITE by handle
constexpr uint32_t kIdxGrpSymReleaseHnd = 0xF006; // WRITE: handle in data, offset 0

// ADS states (AdsDef.h: ADSSTATE) used by the WRITE_CONTROL round-trip.
constexpr uint16_t kAdsStateRun = 5;
constexpr uint16_t kAdsStateStop = 6;

int failures = 0;

void check(bool ok, const char *what)
{
	if (ok) {
		printf("PASS: %s\n", what);
	} else {
		printf("FAIL: %s\n", what);
		++failures;
	}
}

void checkEq(long got, long want, const char *what)
{
	if (got == want) {
		printf("PASS: %s (0x%lx)\n", what, got);
	} else {
		printf("FAIL: %s: got 0x%lx, want 0x%lx\n", what, got, want);
		++failures;
	}
}

} // namespace

int main(int argc, char **argv)
{
	if (argc < 3) {
		fprintf(stderr,
			"usage: %s <router-netid a.b.c.d.e.f> <router-ip[:port]>\n"
			"            [server-port] [expected-device-name] [expect-first-err]\n",
			argv[0]);
		return 2;
	}
	const std::string routerNetIdStr = argv[1];
	const std::string routerAddr = argv[2];
	const uint16_t serverPort = argc > 3 ? uint16_t(strtol(argv[3], nullptr, 0)) : 851;
	const std::string expectedName = argc > 4 ? argv[4] : "";
	const bool negativeMode = argc > 5;
	const long wantFirstErr = negativeMode ? strtol(argv[5], nullptr, 0) : 0;

	// ---- route the router's own NetId through the Go router -------------
	// Client-side only: AdsAddRoute records "for this NetId use a
	// connection to <router>" and dials it. The Go router accepts any conn
	// and dispatches frames addressed to its own NetId to local ports.
	const AmsNetId routerNetId = make_AmsNetId(routerNetIdStr);
	check(static_cast<bool>(routerNetId), "parse router netid");
	const long routeRes = AdsAddRoute(routerNetId, routerAddr.c_str());
	checkEq(routeRes, 0, "AdsAddRoute via router");
	if (routeRes != 0) {
		return 1;
	}

	// ---- open an AdsLib port --------------------------------------------
	const long port = AdsPortOpenEx();
	check(port > 0, "AdsPortOpenEx");
	if (port <= 0) {
		return 1;
	}

	// Value-initialize instead of memset: AmsAddr holds an AmsNetId, whose
	// non-trivial constructor makes memset over it undefined behavior.
	AmsAddr addr{};
	addr.netId = routerNetId;
	addr.port = serverPort;

	// ---- negative mode: the first request must fail with wantFirstErr ---
	if (negativeMode) {
		char deviceName[16]{};
		AdsVersion version{};
		const long res = AdsSyncReadDeviceInfoReqEx(port, &addr, deviceName, &version);
		checkEq(res, wantFirstErr, "READ_DEVICE_INFO rejected with expected code");
		const long closeRes = AdsPortCloseEx(port);
		checkEq(closeRes, 0, "AdsPortCloseEx");
		printf(failures ? "RESULT: FAIL (%d)\n" : "RESULT: OK\n", failures);
		return failures ? 1 : 0;
	}

	// ---- READ_DEVICE_INFO ------------------------------------------------
	// Go server: 24-byte payload {Result u32, Version u8, Revision u8,
	// Build u16, Name[16] NUL-padded}; version 1/1/1000 (server/deviceinfo.go).
	char deviceName[16]{};
	AdsVersion version{};
	const long infoRes = AdsSyncReadDeviceInfoReqEx(port, &addr, deviceName, &version);
	checkEq(infoRes, 0, "AdsSyncReadDeviceInfoReqEx");
	if (infoRes == 0) {
		printf("  device: v%u.%u b%u name='%.*s'\n", version.version,
		       version.revision, version.build, 16, deviceName);
		check(version.version == 1 && version.revision == 1 && version.build == 1000,
		      "device version is 1.1.1000");
		if (!expectedName.empty()) {
			// strncmp stops at the expected name's NUL, so this also
			// enforces the NUL padding of the 16-byte field.
			check(std::strncmp(deviceName, expectedName.c_str(), 16) == 0,
			      "device name matches expected");
		}
	}

	// ---- READ_STATE: the server registered and flipped CONFIG -> RUN ----
	uint16_t adsState = 0, devState = 0;
	const long stateRes = AdsSyncReadStateReqEx(port, &addr, &adsState, &devState);
	checkEq(stateRes, 0, "AdsSyncReadStateReqEx");
	if (stateRes == 0) {
		printf("  adsState=%u devState=%u\n", adsState, devState);
		check(adsState == kAdsStateRun && devState == 0,
		      "state is RUN/0 after registration");
	}

	// ---- WRITE_CONTROL round-trip: STOP then back to RUN ----------------
	// The Go server accepts any state pair < 20 and stores it
	// (server/handler.go handleWriteControl).
	const long stopRes = AdsSyncWriteControlReqEx(port, &addr, kAdsStateStop, 0, 0, nullptr);
	checkEq(stopRes, 0, "AdsSyncWriteControlReqEx (STOP)");
	if (stopRes == 0) {
		adsState = 0;
		const long stRes = AdsSyncReadStateReqEx(port, &addr, &adsState, &devState);
		checkEq(stRes, 0, "AdsSyncReadStateReqEx after STOP");
		check(adsState == kAdsStateStop, "state reads back STOP");
	}
	const long runRes = AdsSyncWriteControlReqEx(port, &addr, kAdsStateRun, 0, 0, nullptr);
	checkEq(runRes, 0, "AdsSyncWriteControlReqEx (RUN)");
	if (runRes == 0) {
		adsState = 0;
		const long stRes = AdsSyncReadStateReqEx(port, &addr, &adsState, &devState);
		checkEq(stRes, 0, "AdsSyncReadStateReqEx after RUN");
		check(adsState == kAdsStateRun, "state reads back RUN");
	}

	// ---- read a symbol by name (READ_WRITE 0xF004, name as write data) --
	// The grounded flow (counsyl-pyads read_by_name; TX1000 documents
	// 0xF004 as READ_SYMVAL_BYNAME). AdsLib sends the name without a
	// trailing NUL (AdsDevice.cpp:74-76); the Go server tolerates both.
	{
		const std::string name = "MAIN.nCounter";
		int32_t value = 0;
		uint32_t bytesRead = 0;
		const long res = AdsSyncReadWriteReqEx2(port, &addr, kIdxGrpSymValByName,
							0, sizeof(value), &value,
							uint32_t(name.size()), name.data(),
							&bytesRead);
		checkEq(res, 0, "read MAIN.nCounter by name (READ_WRITE 0xF004)");
		check(bytesRead == sizeof(value), "by-name read byte count");
		check(value == 42, "MAIN.nCounter == 42");
	}

	// ---- clamped read by name: ask for 2 of the symbol's 4 bytes --------
	{
		const std::string name = "MAIN.nCounter";
		uint8_t value[2]{};
		uint32_t bytesRead = 0;
		const long res = AdsSyncReadWriteReqEx2(port, &addr, kIdxGrpSymValByName,
							0, sizeof(value), value,
							uint32_t(name.size()), name.data(),
							&bytesRead);
		checkEq(res, 0, "clamped read by name (2 of 4 bytes)");
		check(bytesRead == sizeof(value), "clamped read byte count");
		check(value[0] == 42 && value[1] == 0, "clamped bytes are the LE low half of 42");
	}

	// ---- read a BOOL symbol by name (1-byte value) -----------------------
	{
		const std::string name = "MAIN.byFlag";
		uint8_t value = 0;
		uint32_t bytesRead = 0;
		const long res = AdsSyncReadWriteReqEx2(port, &addr, kIdxGrpSymValByName,
							0, 1, &value,
							uint32_t(name.size()), name.data(),
							&bytesRead);
		checkEq(res, 0, "read MAIN.byFlag by name");
		check(bytesRead == 1 && value == 1, "MAIN.byFlag == true");
	}

	// ---- get a handle by name (READ_WRITE 0xF003) ------------------------
	// Handles are insertion-order in the Go server (stable, roadmap S2),
	// so MAIN.nCounter — added first — must come back as handle 1.
	uint32_t handle = 0;
	{
		const std::string name = "MAIN.nCounter";
		uint32_t bytesRead = 0;
		const long res = AdsSyncReadWriteReqEx2(port, &addr, kIdxGrpSymHndByName,
							0, sizeof(handle), &handle,
							uint32_t(name.size()), name.data(),
							&bytesRead);
		checkEq(res, 0, "get handle for MAIN.nCounter (READ_WRITE 0xF003)");
		check(bytesRead == sizeof(handle), "handle read byte count");
		check(handle == 1, "first symbol added has handle 1");
	}

	// ---- read by handle (CMD_READ 0xF005, handle as offset) --------------
	{
		int32_t value = 0;
		uint32_t bytesRead = 0;
		const long res = AdsSyncReadReqEx2(port, &addr, kIdxGrpSymValByHnd,
						   handle, sizeof(value), &value, &bytesRead);
		checkEq(res, 0, "read MAIN.nCounter by handle (CMD_READ 0xF005)");
		check(bytesRead == sizeof(value) && value == 42, "by-handle read == 42");
	}

	// ---- clamped read by handle ------------------------------------------
	{
		uint8_t value[2]{};
		uint32_t bytesRead = 0;
		const long res = AdsSyncReadReqEx2(port, &addr, kIdxGrpSymValByHnd,
						   handle, sizeof(value), value, &bytesRead);
		checkEq(res, 0, "clamped read by handle (2 of 4 bytes)");
		check(bytesRead == sizeof(value), "clamped by-handle byte count");
	}

	// ---- write by handle, read back (CMD_WRITE 0xF005) -------------------
	{
		const int32_t newValue = 1234;
		const long writeRes = AdsSyncWriteReqEx(port, &addr, kIdxGrpSymValByHnd,
							handle, sizeof(newValue), &newValue);
		checkEq(writeRes, 0, "write MAIN.nCounter by handle (CMD_WRITE 0xF005)");

		int32_t value = 0;
		uint32_t bytesRead = 0;
		const long readRes = AdsSyncReadReqEx2(port, &addr, kIdxGrpSymValByHnd,
						       handle, sizeof(value), &value, &bytesRead);
		checkEq(readRes, 0, "read back after write");
		check(value == newValue, "read-back equals written value");
	}

	// ---- atomic write+read in one frame (CMD_READ_WRITE 0xF005) ----------
	// The Go server applies the write and returns the post-write value
	// (SymbolTable.ReadWrite holds the table lock across both).
	{
		const int32_t writeVal = 7777;
		int32_t readVal = 0;
		uint32_t bytesRead = 0;
		const long res = AdsSyncReadWriteReqEx2(port, &addr, kIdxGrpSymValByHnd,
							handle, sizeof(readVal), &readVal,
							sizeof(writeVal), &writeVal, &bytesRead);
		checkEq(res, 0, "atomic READ_WRITE 0xF005");
		check(bytesRead == sizeof(readVal), "READ_WRITE byte count");
		check(readVal == writeVal, "READ_WRITE returns the post-write value");
	}

	// ---- write to a read-only symbol is denied (0x0723) ------------------
	{
		const std::string name = "MAIN.roConst";
		uint32_t roHandle = 0;
		uint32_t bytesRead = 0;
		const long hRes = AdsSyncReadWriteReqEx2(port, &addr, kIdxGrpSymHndByName,
							 0, sizeof(roHandle), &roHandle,
							 uint32_t(name.size()), name.data(),
							 &bytesRead);
		checkEq(hRes, 0, "get handle for MAIN.roConst");
		if (hRes == 0) {
			check(roHandle == 3, "third symbol added has handle 3");
			const int16_t data = 0;
			const long wRes = AdsSyncWriteReqEx(port, &addr, kIdxGrpSymValByHnd,
							    roHandle, sizeof(data), &data);
			checkEq(wRes, ADSERR_DEVICE_ACCESSDENIED,
				"write to read-only symbol denied (0x0723)");
		}
	}

	// ---- write by name is rejected (0x0702, roadmap S3 decision) --------
	// 0xF004 is a read-only service in the Go server: CMD_WRITE with
	// 0xF004 answers ErrInvalidGroup; reference clients write via the
	// handle pair (see server/handler.go write()).
	{
		const int32_t data = 1;
		const long res = AdsSyncWriteReqEx(port, &addr, kIdxGrpSymValByName,
						   0, sizeof(data), &data);
		checkEq(res, ADSERR_DEVICE_INVALIDGRP, "write by name rejected (0x0702)");
	}

	// ---- unknown symbol: symbol-not-found (0x0710) -----------------------
	{
		const std::string name = "MAIN.nope";
		int32_t value = 0;
		uint32_t bytesRead = 0;
		const long res = AdsSyncReadWriteReqEx2(port, &addr, kIdxGrpSymValByName,
							0, sizeof(value), &value,
							uint32_t(name.size()), name.data(),
							&bytesRead);
		checkEq(res, ADSERR_DEVICE_SYMBOLNOTFOUND, "unknown symbol (0x0710)");
	}

	// ---- unknown handle: symbol-not-found (0x0710) -----------------------
	{
		int32_t value = 0;
		uint32_t bytesRead = 0;
		const long res = AdsSyncReadReqEx2(port, &addr, kIdxGrpSymValByHnd,
						   9999, sizeof(value), &value, &bytesRead);
		checkEq(res, ADSERR_DEVICE_SYMBOLNOTFOUND, "unknown handle (0x0710)");
	}

	// ---- release the handle (CMD_WRITE 0xF006, handle in data) -----------
	// AdsLib puts the handle in the write data with offset 0
	// (AdsDevice.cpp:48); the Go server accepts that (and the offset
	// convention). v1 handles are stable, so release only validates.
	{
		const long res = AdsSyncWriteReqEx(port, &addr, kIdxGrpSymReleaseHnd,
						   0, sizeof(handle), &handle);
		checkEq(res, 0, "release handle (CMD_WRITE 0xF006)");
	}

	const long closeRes = AdsPortCloseEx(port);
	checkEq(closeRes, 0, "AdsPortCloseEx");
	printf(failures ? "RESULT: FAIL (%d)\n" : "RESULT: OK\n", failures);
	return failures ? 1 : 0;
}