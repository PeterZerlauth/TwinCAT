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
// writable, true), handle 3 MAIN.roConst (WORD, read-only, 0x0102),
// handle 4 MAIN.pt (BIGTYPE, writable, {1,2,3,4}), handle 5 MAIN.greeting
// (STRING, writable, "hello\0\0"), handle 6 MAIN.wname (WSTRING, writable,
// "hi" UTF-16LE). Keep the two in sync.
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

#include <chrono>
#include <condition_variable>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <mutex>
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

// ---- device-notification callback plumbing ------------------------------
//
// AdsLib delivers pushes asynchronously on its own NotificationDispatcher
// thread (AmsConnection::ReceiveNotification feeds a ring; the dispatcher
// parses it and invokes the user callback). The callback therefore must not
// block and cannot be the place we assert — it records, the main thread
// waits on a condition variable. One file-scope state is enough because the
// checks register and delete notifications one at a time.
//
// Callback buffer layout (AdsNotification.h Notification::Notify): the
// AdsNotificationHeader (non-TwinCAT order: nTimeStamp u64, hNotification
// u32, cbSampleSize u32 — AdsDef.h:412) is followed by cbSampleSize bytes
// of sample data in little-endian, copied out of the ring.
constexpr uint32_t kNotifyHSentinel = 0x4E4F5446u; // 'NOTF', passed as hUser

struct NotifyState {
	std::mutex mu;
	std::condition_variable cv;
	int pushCount = 0;
	uint32_t lastHNotify = 0;
	uint32_t lastCbSampleSize = 0;
	int32_t lastValue = 0;
	uint16_t lastAddrPort = 0;
	uint8_t lastSample[32]; // raw bytes, for string/BIGTYPE pushes
	uint32_t lastSampleLen = 0;
};
NotifyState g_notify;

void notifyCallback(const AmsAddr *pAddr, const AdsNotificationHeader *pHeader,
		    uint32_t hUser)
{
	if (hUser != kNotifyHSentinel) {
		return;
	}
	std::lock_guard<std::mutex> lock(g_notify.mu);
	++g_notify.pushCount;
	g_notify.lastHNotify = pHeader->hNotification;
	g_notify.lastCbSampleSize = pHeader->cbSampleSize;
	// Assemble the DINT little-endian by hand so the check is correct on
	// big-endian hosts too (the ring bytes are the server's LE encoding).
	const uint8_t *data = reinterpret_cast<const uint8_t *>(pHeader + 1);
	int32_t value = 0;
	for (uint32_t i = 0; i < sizeof(value) && i < pHeader->cbSampleSize; ++i) {
		value |= static_cast<int32_t>(static_cast<uint8_t>(data[i])) << (8 * i);
	}
	g_notify.lastValue = value;
	// Keep the raw sample for the string/BIGTYPE push checks.
	const uint32_t cap = pHeader->cbSampleSize < sizeof(g_notify.lastSample)
				 ? pHeader->cbSampleSize
				 : uint32_t(sizeof(g_notify.lastSample));
	for (uint32_t i = 0; i < cap; ++i) {
		g_notify.lastSample[i] = data[i];
	}
	g_notify.lastSampleLen = cap;
	if (pAddr) {
		g_notify.lastAddrPort = pAddr->port;
	}
	g_notify.cv.notify_all();
}

// Wait up to timeout for at least minPushes callbacks; true if reached.
bool waitForPushes(int minPushes, std::chrono::milliseconds timeout)
{
	std::unique_lock<std::mutex> lock(g_notify.mu);
	return g_notify.cv.wait_for(lock, timeout,
				    [&] { return g_notify.pushCount >= minPushes; });
}

// Wait up to timeout; true if no push callback arrived at all.
bool noPushesFor(std::chrono::milliseconds timeout)
{
	std::unique_lock<std::mutex> lock(g_notify.mu);
	g_notify.cv.wait_for(lock, timeout,
			     [&] { return g_notify.pushCount > 0; });
	return g_notify.pushCount == 0;
}

void resetNotifyState()
{
	std::lock_guard<std::mutex> lock(g_notify.mu);
	g_notify.pushCount = 0;
	g_notify.lastHNotify = 0;
	g_notify.lastCbSampleSize = 0;
	g_notify.lastValue = 0;
	g_notify.lastAddrPort = 0;
	g_notify.lastSampleLen = 0;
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

	// ---- BIGTYPE (struct/array/user-defined) symbol ----------------------
	// The Go server stores BIGTYPE as a raw little-endian memory image of
	// any length and moves the bytes as-is on the wire (handle 4 MAIN.pt,
	// 4 bytes, writable — cpp_server_test.go). AdsLib sees opaque bytes.
	{
		const uint8_t initial[4] = {1, 2, 3, 4};
		uint8_t value[4]{};
		uint32_t bytesRead = 0;
		const long readRes = AdsSyncReadReqEx2(port, &addr, kIdxGrpSymValByHnd,
						   4, sizeof(value), value, &bytesRead);
		checkEq(readRes, 0, "read MAIN.pt by handle (CMD_READ 0xF005)");
		check(bytesRead == sizeof(value) &&
		      std::memcmp(value, initial, sizeof(value)) == 0,
		      "MAIN.pt reads back the initial memory image");

		// Read by name through READ_WRITE 0xF004 (name as write data).
		const std::string name = "MAIN.pt";
		uint8_t byName[4]{};
		bytesRead = 0;
		const long nameRes = AdsSyncReadWriteReqEx2(port, &addr, kIdxGrpSymValByName,
							  0, sizeof(byName), byName,
							  uint32_t(name.size()), name.data(),
							  &bytesRead);
		checkEq(nameRes, 0, "read MAIN.pt by name (READ_WRITE 0xF004)");
		check(bytesRead == sizeof(byName) &&
		      std::memcmp(byName, initial, sizeof(byName)) == 0,
		      "MAIN.pt by-name read matches the memory image");

		// Write the exact size, read back.
		const uint8_t updated[4] = {5, 6, 7, 8};
		const long writeRes = AdsSyncWriteReqEx(port, &addr, kIdxGrpSymValByHnd,
							4, sizeof(updated), updated);
		checkEq(writeRes, 0, "write MAIN.pt by handle (CMD_WRITE 0xF005)");
		std::memset(value, 0, sizeof(value));
		bytesRead = 0;
		const long readBackRes = AdsSyncReadReqEx2(port, &addr, kIdxGrpSymValByHnd,
							   4, sizeof(value), value, &bytesRead);
		checkEq(readBackRes, 0, "read MAIN.pt after write");
		check(bytesRead == sizeof(value) &&
		      std::memcmp(value, updated, sizeof(value)) == 0,
		      "MAIN.pt read-back equals the written image");

		// Wrong size: the Go server's exact-size rule rejects it with
		// ADSERR_DEVICE_INVALIDPARM.
		const uint8_t shortImg[3] = {1, 2, 3};
		const long badRes = AdsSyncWriteReqEx(port, &addr, kIdxGrpSymValByHnd,
						      4, sizeof(shortImg), shortImg);
		checkEq(badRes, ADSERR_DEVICE_INVALIDPARM,
			"wrong-size MAIN.pt write rejected (ADSERR_DEVICE_INVALIDPARM)");

		// Atomic write+read in one frame (CMD_READ_WRITE 0xF005).
		const uint8_t atomicWrite[4] = {9, 9, 9, 9};
		uint8_t atomicRead[4]{};
		bytesRead = 0;
		const long rwRes = AdsSyncReadWriteReqEx2(port, &addr, kIdxGrpSymValByHnd,
							  4, sizeof(atomicRead), atomicRead,
							  sizeof(atomicWrite), atomicWrite,
							  &bytesRead);
		checkEq(rwRes, 0, "atomic READ_WRITE on MAIN.pt");
		check(bytesRead == sizeof(atomicRead) &&
		      std::memcmp(atomicRead, atomicWrite, sizeof(atomicWrite)) == 0,
		      "atomic READ_WRITE returns the post-write image");
	}

	// ---- STRING symbol: fixed NUL-terminated buffer ----------------------
	// The buffer length IS the wire size; a write replaces the whole
	// buffer (AdsLib's "overwrite the entire array" rule). Handle 5,
	// 7 bytes, initial image "hello\0\0".
	{
		const uint8_t initial[7] = {'h', 'e', 'l', 'l', 'o', 0, 0};
		uint8_t value[7]{};
		uint32_t bytesRead = 0;

		// Read by name (READ_WRITE 0xF004).
		const std::string name = "MAIN.greeting";
		const long nameRes = AdsSyncReadWriteReqEx2(port, &addr,
							    kIdxGrpSymValByName,
							    0, sizeof(value), value,
							    uint32_t(name.size()),
							    name.data(), &bytesRead);
		checkEq(nameRes, 0, "read MAIN.greeting by name (READ_WRITE 0xF004)");
		check(bytesRead == sizeof(value) &&
		      std::memcmp(value, initial, sizeof(value)) == 0,
		      "MAIN.greeting reads back the initial buffer");

		// Get the handle (READ_WRITE 0xF003): fifth symbol added.
		uint32_t strHandle = 0;
		bytesRead = 0;
		const long hRes = AdsSyncReadWriteReqEx2(port, &addr,
							 kIdxGrpSymHndByName,
							 0, sizeof(strHandle),
							 &strHandle,
							 uint32_t(name.size()),
							 name.data(), &bytesRead);
		checkEq(hRes, 0, "get handle for MAIN.greeting");
		check(strHandle == 5, "fifth symbol added has handle 5");

		// Read by handle (CMD_READ 0xF005).
		std::memset(value, 0, sizeof(value));
		bytesRead = 0;
		const long hReadRes = AdsSyncReadReqEx2(port, &addr,
							kIdxGrpSymValByHnd,
							strHandle, sizeof(value),
							value, &bytesRead);
		checkEq(hReadRes, 0, "read MAIN.greeting by handle (CMD_READ 0xF005)");
		check(bytesRead == sizeof(value) &&
		      std::memcmp(value, initial, sizeof(value)) == 0,
		      "by-handle read matches the initial buffer");

		// Full-buffer overwrite by handle: "bye" must erase "hello"
		// entirely, trailing NULs included.
		const uint8_t updated[7] = {'b', 'y', 'e', 0, 0, 0, 0};
		const long wRes = AdsSyncWriteReqEx(port, &addr,
						    kIdxGrpSymValByHnd,
						    strHandle, sizeof(updated),
						    updated);
		checkEq(wRes, 0, "write MAIN.greeting by handle (CMD_WRITE 0xF005)");
		std::memset(value, 0, sizeof(value));
		bytesRead = 0;
		const long rbRes = AdsSyncReadReqEx2(port, &addr,
						     kIdxGrpSymValByHnd,
						     strHandle, sizeof(value),
						     value, &bytesRead);
		checkEq(rbRes, 0, "read MAIN.greeting after write");
		check(bytesRead == sizeof(value) &&
		      std::memcmp(value, updated, sizeof(value)) == 0,
		      "STRING write overwrites the entire buffer");

		// Short write: the exact-size rule rejects it (0x070B).
		const uint8_t shortBuf[3] = {'n', 'o', 'p'};
		const long badRes = AdsSyncWriteReqEx(port, &addr,
						      kIdxGrpSymValByHnd,
						      strHandle, sizeof(shortBuf),
						      shortBuf);
		checkEq(badRes, ADSERR_DEVICE_INVALIDPARM,
			"short STRING write rejected (ADSERR_DEVICE_INVALIDPARM)");

		// Write by name (0xF004): name + NUL + the full buffer.
		const uint8_t byName[7] = {'h', 'i', 0, 0, 0, 0, 0};
		std::string payload;
		payload.append(name);
		payload.push_back('\0');
		payload.append(reinterpret_cast<const char*>(byName),
			       sizeof(byName));
		const long wnRes = AdsSyncWriteReqEx(port, &addr,
						     kIdxGrpSymValByName,
						     0,
						     uint32_t(payload.size()),
						     payload.data());
		checkEq(wnRes, 0, "write MAIN.greeting by name (0xF004)");

		// The write-by-name result reads back over the handle.
		std::memset(value, 0, sizeof(value));
		bytesRead = 0;
		const long rb2Res = AdsSyncReadReqEx2(port, &addr,
						      kIdxGrpSymValByHnd,
						      strHandle, sizeof(value),
						      value, &bytesRead);
		checkEq(rb2Res, 0, "read MAIN.greeting after write-by-name");
		check(bytesRead == sizeof(value) &&
		      std::memcmp(value, byName, sizeof(byName)) == 0,
		      "write-by-name result reads back over the handle");
	}

	// ---- WSTRING symbol: UTF-16LE code units -----------------------------
	// Handle 6, 6 bytes: 'h','i' as UTF-16LE plus a NUL unit.
	{
		const uint8_t initial[6] = {0x68, 0x00, 0x69, 0x00, 0x00, 0x00};
		uint8_t value[6]{};
		uint32_t bytesRead = 0;
		const std::string name = "MAIN.wname";

		const long nameRes = AdsSyncReadWriteReqEx2(port, &addr,
							    kIdxGrpSymValByName,
							    0, sizeof(value),
							    value,
							    uint32_t(name.size()),
							    name.data(),
							    &bytesRead);
		checkEq(nameRes, 0, "read MAIN.wname by name (READ_WRITE 0xF004)");
		check(bytesRead == sizeof(value) &&
		      std::memcmp(value, initial, sizeof(value)) == 0,
		      "MAIN.wname reads back UTF-16LE 'hi'");

		// Handle: sixth symbol added.
		uint32_t wHandle = 0;
		bytesRead = 0;
		const long hRes = AdsSyncReadWriteReqEx2(port, &addr,
							 kIdxGrpSymHndByName,
							 0, sizeof(wHandle),
							 &wHandle,
							 uint32_t(name.size()),
							 name.data(), &bytesRead);
		checkEq(hRes, 0, "get handle for MAIN.wname");
		check(wHandle == 6, "sixth symbol added has handle 6");

		// Full-buffer overwrite: 'h','o' + NUL unit.
		const uint8_t updated[6] = {0x68, 0x00, 0x6F, 0x00, 0x00, 0x00};
		const long wRes = AdsSyncWriteReqEx(port, &addr,
						    kIdxGrpSymValByHnd,
						    wHandle, sizeof(updated),
						    updated);
		checkEq(wRes, 0, "write MAIN.wname by handle (CMD_WRITE 0xF005)");
		std::memset(value, 0, sizeof(value));
		bytesRead = 0;
		const long rbRes = AdsSyncReadReqEx2(port, &addr,
						     kIdxGrpSymValByHnd,
						     wHandle, sizeof(value),
						     value, &bytesRead);
		checkEq(rbRes, 0, "read MAIN.wname after write");
		check(bytesRead == sizeof(value) &&
		      std::memcmp(value, updated, sizeof(value)) == 0,
		      "WSTRING write reads back as UTF-16LE 'ho'");

		// Odd size: the exact-size rule rejects it (0x070B).
		const uint8_t odd[5] = {1, 2, 3, 4, 5};
		const long badRes = AdsSyncWriteReqEx(port, &addr,
						      kIdxGrpSymValByHnd,
						      wHandle, sizeof(odd), odd);
		checkEq(badRes, ADSERR_DEVICE_INVALIDPARM,
			"odd-size WSTRING write rejected (ADSERR_DEVICE_INVALIDPARM)");
	}

	// ---- device notifications (phase 2: 0x06 / 0x07 / push 0x08) ---------
	//
	// The Go server serves handle-based notifications only (IGrpSymValByHnd
	// 0xF005; name-based resolves to a handle client-side) and pushes the
	// full symbol value. cbLength must be >= the symbol size (4 for the
	// DINT) or the client's dispatcher would abort the stream, so the server
	// rejects a too-small watch with 0x0717 — here we declare exactly 4.
	//
	// SERVERONCHA: the server pushes when a write changes the value. The
	// callback fires on the dispatcher thread, so we wait on a condition
	// variable rather than expecting synchronous delivery.
	{
		resetNotifyState();
		AdsNotificationAttrib attrib{};
		attrib.cbLength = sizeof(int32_t);
		attrib.nTransMode = ADSTRANS_SERVERONCHA;
		attrib.nMaxDelay = 0;
		attrib.nCycleTime = 0; // change filter, ignored by the server
		uint32_t hNotify = 0;
		const long addRes = AdsSyncAddDeviceNotificationReqEx(
			port, &addr, kIdxGrpSymValByHnd, handle, &attrib,
			notifyCallback, kNotifyHSentinel, &hNotify);
		checkEq(addRes, 0, "ADD ONCHA notification (0x06)");
		check(hNotify != 0, "ADD returned a non-zero handle");
		if (addRes == 0 && hNotify != 0) {
			const int32_t newValue = 555555;
			const long writeRes = AdsSyncWriteReqEx(port, &addr,
								kIdxGrpSymValByHnd,
								handle, sizeof(newValue), &newValue);
			checkEq(writeRes, 0, "write to trigger ONCHA push");
			check(waitForPushes(1, std::chrono::seconds(5)),
			      "ONCHA push arrived");
			{
				std::lock_guard<std::mutex> lock(g_notify.mu);
				check(g_notify.lastHNotify == hNotify,
				      "push carries the ADD handle");
				check(g_notify.lastCbSampleSize == sizeof(int32_t),
				      "push sample size == 4");
				check(g_notify.lastValue == newValue,
				      "pushed value == written value");
				check(g_notify.lastAddrPort == serverPort,
				      "push addressed to the server port");
			}
			const long delRes = AdsSyncDelDeviceNotificationReqEx(
				port, &addr, hNotify);
			checkEq(delRes, 0, "DEL notification (0x07)");
		}
	}

	// ---- ONCHA push carries the full STRING buffer -----------------------
	// The server pushes the whole NUL-terminated buffer, so the raw-sample
	// check proves string payloads cross the wire byte-for-byte.
	{
		resetNotifyState();
		AdsNotificationAttrib attrib{};
		attrib.cbLength = 7;
		attrib.nTransMode = ADSTRANS_SERVERONCHA;
		attrib.nMaxDelay = 0;
		attrib.nCycleTime = 0;
		uint32_t hNotify = 0;
		const long addRes = AdsSyncAddDeviceNotificationReqEx(
			port, &addr, kIdxGrpSymValByHnd, 5, &attrib,
			notifyCallback, kNotifyHSentinel, &hNotify);
		checkEq(addRes, 0, "ADD ONCHA notification on STRING (0x06)");
		check(hNotify != 0, "STRING ADD returned a non-zero handle");
		if (addRes == 0 && hNotify != 0) {
			const uint8_t pushed[7] = {'p', 'u', 's', 'h', 0, 0, 0};
			uint8_t payload[21]; // "MAIN.greeting" + NUL + 7 bytes
			std::memcpy(payload, "MAIN.greeting", 13);
			payload[13] = 0;
			std::memcpy(payload + 14, pushed, 7);
			const long writeRes = AdsSyncWriteReqEx(
				port, &addr, kIdxGrpSymValByName, 0,
				sizeof(payload), payload);
			checkEq(writeRes, 0, "write STRING to trigger ONCHA push");
			check(waitForPushes(1, std::chrono::seconds(5)),
			      "STRING ONCHA push arrived");
			{
				std::lock_guard<std::mutex> lock(g_notify.mu);
				check(g_notify.lastCbSampleSize == 7,
				      "STRING push sample size == 7");
				check(g_notify.lastSampleLen == 7 &&
				      std::memcmp(g_notify.lastSample, pushed, 7) == 0,
				      "pushed bytes == written STRING buffer");
			}
			const long delRes = AdsSyncDelDeviceNotificationReqEx(
				port, &addr, hNotify);
			checkEq(delRes, 0, "DEL STRING notification (0x07)");
		}
	}

	// ---- ONCHA push carries a BIGTYPE memory image -----------------------
	// MAIN.pt holds {9,9,9,9} from the atomic check, so writing {7,7,7,7}
	// is a change and must produce a 4-byte raw-image push.
	{
		resetNotifyState();
		AdsNotificationAttrib attrib{};
		attrib.cbLength = 4;
		attrib.nTransMode = ADSTRANS_SERVERONCHA;
		attrib.nMaxDelay = 0;
		attrib.nCycleTime = 0;
		uint32_t hNotify = 0;
		const long addRes = AdsSyncAddDeviceNotificationReqEx(
			port, &addr, kIdxGrpSymValByHnd, 4, &attrib,
			notifyCallback, kNotifyHSentinel, &hNotify);
		checkEq(addRes, 0, "ADD ONCHA notification on BIGTYPE (0x06)");
		check(hNotify != 0, "BIGTYPE ADD returned a non-zero handle");
		if (addRes == 0 && hNotify != 0) {
			const uint8_t pushed[4] = {7, 7, 7, 7};
			const long writeRes = AdsSyncWriteReqEx(
				port, &addr, kIdxGrpSymValByHnd, 4,
				sizeof(pushed), pushed);
			checkEq(writeRes, 0, "write BIGTYPE to trigger ONCHA push");
			check(waitForPushes(1, std::chrono::seconds(5)),
			      "BIGTYPE ONCHA push arrived");
			{
				std::lock_guard<std::mutex> lock(g_notify.mu);
				check(g_notify.lastCbSampleSize == 4,
				      "BIGTYPE push sample size == 4");
				check(g_notify.lastSampleLen == 4 &&
				      std::memcmp(g_notify.lastSample, pushed, 4) == 0,
				      "pushed bytes == written BIGTYPE image");
			}
			const long delRes = AdsSyncDelDeviceNotificationReqEx(
				port, &addr, hNotify);
			checkEq(delRes, 0, "DEL BIGTYPE notification (0x07)");
		}
	}

	// ---- ADD with an unsupported trans mode is rejected (0x0713) ---------
	{
		AdsNotificationAttrib attrib{};
		attrib.cbLength = sizeof(int32_t);
		attrib.nTransMode = ADSTRANS_NOTRANS; // server serves only 3 and 4
		attrib.nMaxDelay = 0;
		attrib.nCycleTime = 0;
		uint32_t hNotify = 0;
		const long addRes = AdsSyncAddDeviceNotificationReqEx(
			port, &addr, kIdxGrpSymValByHnd, handle, &attrib,
			notifyCallback, kNotifyHSentinel, &hNotify);
		checkEq(addRes, ADSERR_DEVICE_TRANSMODENOTSUPP,
			"ADD with bad trans mode rejected (0x0713)");
	}

	// ---- DEL of a handle that was never registered fails cleanly --------
	// AdsLib tracks notifications per client port and short-circuits a DEL
	// whose handle is not in its local table with ADSERR_CLIENT_REMOVEHASH,
	// before any request reaches the server (AmsPort.cpp:41-51). So the
	// server's own "unknown handle" answer (ErrNotifyHandleInvalid, 0x0714)
	// is not reachable through this API — it is covered by the Go unit test
	// server/notification_test.go. This check only confirms the bogus DEL
	// fails cleanly (no crash, no hang).
	{
		const long delRes = AdsSyncDelDeviceNotificationReqEx(
			port, &addr, 0xFFFFFFFFu);
		checkEq(delRes, ADSERR_CLIENT_REMOVEHASH,
			"DEL unregistered handle fails cleanly (client REMOVEHASH)");
	}

	// ---- SERVERCYCLE: the server pushes the current value periodically ---
	// cycleTime is in 100ns units; 100ms keeps the first tick quick without
	// spamming. The first push carries the symbol's value at tick time.
	{
		resetNotifyState();
		int32_t current = 0;
		uint32_t bytesRead = 0;
		const long readRes = AdsSyncReadReqEx2(port, &addr,
						       kIdxGrpSymValByHnd,
						       handle, sizeof(current),
						       &current, &bytesRead);
		checkEq(readRes, 0, "read current value before cycle watch");
		AdsNotificationAttrib attrib{};
		attrib.cbLength = sizeof(int32_t);
		attrib.nTransMode = ADSTRANS_SERVERCYCLE;
		attrib.nMaxDelay = 0;
		attrib.nCycleTime = 1000000; // 100ms in 100ns units
		uint32_t hNotify = 0;
		const long addRes = AdsSyncAddDeviceNotificationReqEx(
			port, &addr, kIdxGrpSymValByHnd, handle, &attrib,
			notifyCallback, kNotifyHSentinel, &hNotify);
		checkEq(addRes, 0, "ADD SERVERCYCLE notification (0x06)");
		check(hNotify != 0, "cycle ADD returned a non-zero handle");
		if (addRes == 0 && hNotify != 0) {
			check(waitForPushes(1, std::chrono::seconds(5)),
			      "SERVERCYCLE push arrived");
			{
				std::lock_guard<std::mutex> lock(g_notify.mu);
				check(g_notify.lastHNotify == hNotify,
				      "cycle push carries the ADD handle");
				check(g_notify.lastCbSampleSize == sizeof(int32_t),
				      "cycle push sample size == 4");
				check(g_notify.lastValue == current,
				      "cycle push carries the current value");
			}
			const long delRes = AdsSyncDelDeviceNotificationReqEx(
				port, &addr, hNotify);
			checkEq(delRes, 0, "DEL cycle notification (0x07)");
		}
	}

	// ---- raw index group notification (arbitrary IGroup/IOffset) --------
	//
	// AdsLib watches any index group, not just symbol handles: the server
	// seeds the watch with one read, then re-reads it on every push. The
	// harness server has no hooks, so 0x4040 (PLC memory image) serves the
	// synthetic zero image: the cycle watch pushes zeros, and ONCHA never
	// fires because the value never changes.
	{
		resetNotifyState();
		constexpr uint32_t kIdxGrpPlcMemImage = 0x4040;
		AdsNotificationAttrib attrib{};
		attrib.cbLength = 4;
		attrib.nTransMode = ADSTRANS_SERVERCYCLE;
		attrib.nMaxDelay = 0;
		attrib.nCycleTime = 1000000; // 100ms in 100ns units
		uint32_t hNotify = 0;
		const long addRes = AdsSyncAddDeviceNotificationReqEx(
			port, &addr, kIdxGrpPlcMemImage, 0, &attrib,
			notifyCallback, kNotifyHSentinel, &hNotify);
		checkEq(addRes, 0, "ADD raw cycle notification on 0x4040 (0x06)");
		check(hNotify != 0, "raw cycle ADD returned a non-zero handle");
		if (addRes == 0 && hNotify != 0) {
			check(waitForPushes(2, std::chrono::seconds(5)),
			      "raw cycle pushes arrived");
			{
				std::lock_guard<std::mutex> lock(g_notify.mu);
				check(g_notify.lastHNotify == hNotify,
				      "raw cycle push carries the ADD handle");
				check(g_notify.lastCbSampleSize == 4,
				      "raw cycle push sample size == 4");
				check(g_notify.lastValue == 0 &&
				      g_notify.lastSampleLen == 4,
				      "raw cycle push carries the zero image");
			}
			const long delRes = AdsSyncDelDeviceNotificationReqEx(
				port, &addr, hNotify);
			checkEq(delRes, 0, "DEL raw cycle notification (0x07)");
		}
	}

	// ---- raw ONCHA watch accepted; the zeros never change ----------------
	{
		resetNotifyState();
		constexpr uint32_t kIdxGrpPlcMemImage = 0x4040;
		AdsNotificationAttrib attrib{};
		attrib.cbLength = 4;
		attrib.nTransMode = ADSTRANS_SERVERONCHA;
		attrib.nMaxDelay = 0;
		attrib.nCycleTime = 0; // purely event-driven
		uint32_t hNotify = 0;
		const long addRes = AdsSyncAddDeviceNotificationReqEx(
			port, &addr, kIdxGrpPlcMemImage, 0, &attrib,
			notifyCallback, kNotifyHSentinel, &hNotify);
		checkEq(addRes, 0, "ADD raw ONCHA notification on 0x4040 (0x06)");
		check(hNotify != 0, "raw ONCHA ADD returned a non-zero handle");
		if (addRes == 0 && hNotify != 0) {
			// Nothing writes 0x4040, so no push may arrive.
			check(noPushesFor(std::chrono::milliseconds(300)),
			      "raw ONCHA on an unchanging value stays silent");
			const long delRes = AdsSyncDelDeviceNotificationReqEx(
				port, &addr, hNotify);
			checkEq(delRes, 0, "DEL raw ONCHA notification (0x07)");
		}
	}

	// ---- ADD on a group the server cannot read is rejected (0x0702) ------
	{
		AdsNotificationAttrib attrib{};
		attrib.cbLength = 4;
		attrib.nTransMode = ADSTRANS_SERVERONCHA;
		attrib.nMaxDelay = 0;
		attrib.nCycleTime = 0;
		uint32_t hNotify = 0;
		const long addRes = AdsSyncAddDeviceNotificationReqEx(
			port, &addr, 0x9999, 0, &attrib,
			notifyCallback, kNotifyHSentinel, &hNotify);
		checkEq(addRes, ADSERR_DEVICE_INVALIDGRP,
			"ADD on unknown group rejected (0x0702)");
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

	// ---- write by name (0xF004, server-defined convention) --------------
	// No reference client defines this flow (AdsLib writes via the handle
	// pair), so the Go server defines it: the write data carries the
	// NUL-terminated symbol name followed by the value bytes (see
	// server/handler.go splitWriteByName). The same table rules as the
	// handle path apply.
	{
		// Successful write: name + NUL + a 4-byte DINT value.
		const std::string name = "MAIN.nCounter";
		const int32_t value = 7;
		std::string payload;
		payload.append(name);
		payload.push_back('\0');
		payload.append(reinterpret_cast<const char*>(&value), sizeof(value));
		const long wRes = AdsSyncWriteReqEx(port, &addr, kIdxGrpSymValByName,
							0, uint32_t(payload.size()), payload.data());
		checkEq(wRes, 0, "write MAIN.nCounter by name (0xF004)");

		// Read it back through the handle path.
		uint32_t bytesRead = 0;
		int32_t readBack = 0;
		const long rRes = AdsSyncReadReqEx2(port, &addr, kIdxGrpSymValByHnd,
						   1, sizeof(readBack), &readBack, &bytesRead);
		checkEq(rRes, 0, "read MAIN.nCounter after write-by-name");
		check(readBack == value, "write-by-name value read back");

		// Read-only symbol: denied like on the handle path.
		std::string roPayload;
		roPayload.append("MAIN.roConst");
		roPayload.push_back('\0');
		const int16_t roValue = 0;
		roPayload.append(reinterpret_cast<const char*>(&roValue),
					sizeof(roValue));
		const long roRes = AdsSyncWriteReqEx(port, &addr,
				kIdxGrpSymValByName, 0,
				uint32_t(roPayload.size()), roPayload.data());
		checkEq(roRes, ADSERR_DEVICE_ACCESSDENIED,
			"write-by-name to read-only denied (0x0723)");

		// Unknown symbol: symbol-not-found.
		std::string unkPayload;
		unkPayload.append("MAIN.nope");
		unkPayload.push_back('\0');
		unkPayload.push_back('\1');
		const long unkRes = AdsSyncWriteReqEx(port, &addr,
				kIdxGrpSymValByName, 0,
				uint32_t(unkPayload.size()), unkPayload.data());
		checkEq(unkRes, ADSERR_DEVICE_SYMBOLNOTFOUND,
			"write-by-name unknown symbol (0x0710)");

		// Missing NUL after the name: bad payload. The data must hold no
		// 0x00 byte at all, or the server would split at the first one.
		const std::string noNul = "MAIN.nCounter";
		const long badRes = AdsSyncWriteReqEx(port, &addr,
				kIdxGrpSymValByName, 0,
				uint32_t(noNul.size()), noNul.data());
		checkEq(badRes, ADSERR_DEVICE_INVALIDPARM,
			"write-by-name missing NUL rejected (0x070B)");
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