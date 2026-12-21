// SPDX-License-Identifier: MIT
//
// client — drives the **original C++ AdsLib** through the Go router.
//
// Topology (identical to production usage, where the router replaces the
// Windows AMS router):
//
//   client.cpp ──(route: mockNetId -> 127.0.0.1)──> Go router (:48898)
//                                                        │
//                                                        │ route table
//                                                        v
//                                              mock_server (AMS responder)
//
// The client never knows about the mock server: it just adds a route for the
// mock's NetId pointing at the Go router, opens a port, and issues ordinary
// AdsLib requests. The Go router forwards them over its own route.
//
// Exit codes: 0 on success, 1 on any failure, 2 on bad usage.

#include "AdsLib.h"
#include "AdsDef.h" // make_AmsNetId, operator< for AmsNetId/AmsAddr

#include <cstdint>
#include <cstdio>
#include <string>
#include <vector>

namespace {

// AMS index groups used by the test (ADSIGRP_* from AdsDef.h / ads/cmd.go).
constexpr uint32_t kIdxGrpSymTab = 0xF000;
constexpr uint32_t kIdxGrpSymName = 0xF001;
constexpr uint32_t kIdxOffTest = 0x1234;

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
			"usage: %s <mock-netid a.b.c.d.e.f> <router-ip>\n",
			argv[0]);
		return 2;
	}
	const std::string netIdStr = argv[1];
	const std::string routerIp = argv[2];

	// ---- route the mock server's NetId through the Go router ------------
	const AmsNetId mockNetId = make_AmsNetId(netIdStr);
	check(static_cast<bool>(mockNetId), "parse mock netid");
	const long routeRes = AdsAddRoute(mockNetId, routerIp.c_str());
	checkEq(routeRes, 0, "AdsAddRoute via router");

	// ---- open an AdsLib port --------------------------------------------
	const long port = AdsPortOpenEx();
	check(port > 0, "AdsPortOpenEx");
	if (port <= 0) {
		return 1;
	}

	// Value-initialize instead of memset: AmsAddr holds an AmsNetId, whose
	// non-trivial constructor makes memset over it undefined behavior.
	AmsAddr addr{};
	addr.netId = mockNetId;
	addr.port = 10000; // a "server" port on the mock (accepted as-is)

	// ---- READ_DEVICE_INFO ------------------------------------------------
	char deviceName[16] {};
	AdsVersion version {};
	const long infoRes = AdsSyncReadDeviceInfoReqEx(port, &addr,
							deviceName,
							&version);
	checkEq(infoRes, 0, "AdsSyncReadDeviceInfoReqEx");
	if (infoRes == 0) {
		printf("  device: v%u.%u b%u name='%.*s'\n", version.version,
		       version.revision, version.build, 16, deviceName);
	}

	// ---- READ_STATE ------------------------------------------------------
	uint16_t adsState = 0, devState = 0;
	const long stateRes =
		AdsSyncReadStateReqEx(port, &addr, &adsState, &devState);
	checkEq(stateRes, 0, "AdsSyncReadStateReqEx");
	if (stateRes == 0) {
		printf("  adsState=%u devState=%u\n", adsState, devState);
	}

	// ---- WRITE_CONTROL ---------------------------------------------------
	const long ctrlRes = AdsSyncWriteControlReqEx(port, &addr, 5, 0, 0, nullptr);
	checkEq(ctrlRes, 0, "AdsSyncWriteControlReqEx");
	if (ctrlRes != 0) {
		return 1;
	}


	// ---- WRITE then READ back -------------------------------------------
	// Write a known pattern to (kIdxGrpSymTab, kIdxOffTest), then read it
	// back and compare. This proves the full round trip client->router->
	// mock->router->client with payload integrity.
	const std::vector<uint8_t> pattern = { 0xDE, 0xAD, 0xBE, 0xEF,
					       0x01, 0x02, 0x03, 0x04 };
	const long writeRes = AdsSyncWriteReqEx(port, &addr, kIdxGrpSymTab,
						kIdxOffTest,
						uint32_t(pattern.size()),
						pattern.data());
	checkEq(writeRes, 0, "AdsSyncWriteReqEx");

	std::vector<uint8_t> readback(pattern.size(), 0);
	uint32_t bytesRead = 0;
	const long readRes = AdsSyncReadReqEx2(port, &addr, kIdxGrpSymTab,
					       kIdxOffTest,
					       uint32_t(readback.size()),
					       readback.data(),
					       &bytesRead);
	checkEq(readRes, 0, "AdsSyncReadReqEx2");
	check(bytesRead == pattern.size(), "read byte count");
	check(readback == pattern, "read-back equals written pattern");

	// ---- Large Payload Round-trip -------------------------------------------
	// Verify that the router handles larger frames (up to 4 MiB limit) without
	// truncation or failure. Testing 1 MiB here.
	const size_t largeLen = 1024 * 1024;
	std::vector<uint8_t> largePattern(largeLen);
	for (size_t i = 0; i < largeLen; ++i) {
		largePattern[i] = uint8_t(i % 256);
	}
	const long largeWriteRes = AdsSyncWriteReqEx(port, &addr, kIdxGrpSymTab,
						kIdxOffTest + 0x1000,
						uint32_t(largeLen),
						largePattern.data());
	checkEq(largeWriteRes, 0, "AdsSyncWriteReqEx (1MiB)");

	std::vector<uint8_t> largeReadback(largeLen, 0);
	uint32_t largeBytesRead = 0;
	const long largeReadRes = AdsSyncReadReqEx2(port, &addr, kIdxGrpSymTab,
					       kIdxOffTest + 0x1000,
					       uint32_t(largeLen),
					       largeReadback.data(),
					       &largeBytesRead);
	checkEq(largeReadRes, 0, "AdsSyncReadReqEx2 (1MiB)");
	check(largeBytesRead == largeLen, "large read byte count");
	check(largeReadback == largePattern, "large read-back equals written pattern");
	if (largeReadRes != 0 || largeBytesRead != largeLen || largeReadback != largePattern) {
		return 1;
	}
	printf("  large payload: %zu bytes round-tripped successfully\n", largeLen);
	// ---- END Large Payload Round-trip ---------------------------------------

	// ---- a second, independent read (pattern fallback) -------------------
	// An offset that was never written falls back to the mock's pattern.
	std::vector<uint8_t> other(4, 0);
	uint32_t otherRead = 0;
	const long otherRes = AdsSyncReadReqEx2(port, &addr, kIdxGrpSymName,
						kIdxOffTest, 4,
						other.data(), &otherRead);
	checkEq(otherRes, 0, "AdsSyncReadReqEx2 (pattern fallback)");
	check(otherRead == 4, "pattern read length");
	if (otherRead == 4) {
		printf("  pattern: %02X %02X %02X %02X\n", other[0],
		       other[1], other[2], other[3]);
	}

	const long closeRes = AdsPortCloseEx(port);
	checkEq(closeRes, 0, "AdsPortCloseEx");
	printf(failures ? "RESULT: FAIL (%d)\n" : "RESULT: OK\n", failures);
	return failures ? 1 : 0;
}