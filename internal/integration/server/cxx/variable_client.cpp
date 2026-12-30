// SPDX-License-Identifier: MIT
//
// variable_client — drives the **original C++ AdsLib** high-level OO APIs
// (AdsDevice, AdsVariable<T>, AdsNotification, GetTimeout/SetTimeout) over a
// plain AMS route against the Go server.
//
// Topology (same route as server_client, but everything rides the OO
// wrappers instead of the raw AdsSync* C API):
//
//   variable_client ──(plain route)──> Go router ──> Go server (:851)
//
// The AdsDevice constructor adds the route via AmsRouter::AddRoute (the same
// code path AdsAddRoute uses) and opens a local port. AdsVariable<T> resolves
// the symbol handle (0xF003) and reads/writes through 0xF005. AdsNotification
// registers an ONCHA callback (0x06) and releases the symbol + notification
// handles on destruction (0xF006 / 0x07) — RAII.
//
// Output lines the Go harness greps:
//   ROUTE-FAIL: 0x<code>   route establishment (or port open) failed
//   ADS-FAIL: 0x<code>     a request after the route was up failed
//   PASS:/FAIL: per check; RESULT: OK / RESULT: FAIL (n)
//
// Exit codes: 0 on success, 1 on any failure, 2 on bad usage.

#include "AdsLib.h"
#include "AdsDef.h" // make_AmsNetId, ADSIGRP_*, ADSTRANS_*, headers
#include "AdsDevice.h"
#include "AdsVariable.h"
#include "AdsNotificationOOI.h"
#include "GatewayConfig.h"

#include <chrono>
#include <condition_variable>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <memory>
#include <mutex>
#include <string>

namespace {

constexpr uint32_t kServerPort = 851;	        // the Go server's AMS port
constexpr uint32_t kNotifyHSentinel = 0x4E4F5446u; // 'NOTF', passed as hUser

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

// --- notification plumbing (mirrors server_client.cpp) -------------------
struct NotifyState {
	std::mutex mu;
	std::condition_variable cv;
	int pushCount = 0;
	uint32_t lastCbSampleSize = 0;
	uint8_t lastSample[32];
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
	g_notify.lastCbSampleSize = pHeader->cbSampleSize;
	// Sample bytes follow the header (AdsDef.h: nTimeStamp u64,
	// hNotification u32, cbSampleSize u32), little-endian.
	const uint8_t *data = reinterpret_cast<const uint8_t *>(pHeader + 1);
	const uint32_t cap =
		pHeader->cbSampleSize < sizeof(g_notify.lastSample)
			? pHeader->cbSampleSize
			: uint32_t(sizeof(g_notify.lastSample));
	for (uint32_t i = 0; i < cap; ++i) {
		g_notify.lastSample[i] = data[i];
	}
	g_notify.lastSampleLen = cap;
	(void)pAddr;
	g_notify.cv.notify_all();
}

bool waitForPushes(int minPushes, std::chrono::milliseconds timeout)
{
	std::unique_lock<std::mutex> lock(g_notify.mu);
	return g_notify.cv.wait_for(lock, timeout,
				    [&] { return g_notify.pushCount >= minPushes; });
}

void resetNotifyState()
{
	std::lock_guard<std::mutex> lock(g_notify.mu);
	g_notify.pushCount = 0;
	g_notify.lastCbSampleSize = 0;
	g_notify.lastSampleLen = 0;
}

} // namespace

int main(int argc, char **argv)
{
	if (argc < 3) {
		fprintf(stderr,
			"usage: %s <router-netid a.b.c.d.e.f> <router-ip[:port]>\n",
			argv[0]);
		return 2;
	}
	const std::string netIdStr = argv[1];
	const std::string gateway = argv[2];

	const AmsNetId targetNetId = make_AmsNetId(netIdStr);
	if (!static_cast<bool>(targetNetId)) {
		fprintf(stderr, "bad netid: %s\n", netIdStr.c_str());
		return 2;
	}

	// Plain route: GatewayConfig defaults to TlsConfig::Mode::NONE.
	bhf::ads::GatewayConfig gw(gateway);

	// ---- add the route and open a port (constructor) --------------------
	std::unique_ptr<AdsDevice> dev;
	try {
		dev.reset(new AdsDevice(gw, targetNetId, kServerPort));
	} catch (const AdsException &e) {
		printf("ROUTE-FAIL: 0x%lx\n", e.errorCode);
		return 1;
	}
	check(true, "plain route + port open (AdsDevice ctor)");

	try {
		// ---- AdsVariable<int32_t> by symbol name (0xF005) -----------
		{
			AdsVariable<int32_t> counter(*dev, "MAIN.nCounter");
			const int32_t v = counter; // operator int32_t()
			checkEq(static_cast<long>(v), 42L,
				"AdsVariable<DINT> read MAIN.nCounter == 42");
			counter = 7; // operator=(int32_t)
			const int32_t v2 = counter;
			checkEq(static_cast<long>(v2), 7L,
				"AdsVariable<DINT> write 7 + read back");
			counter = 42; // restore for the checks below
		}

		// ---- AdsVariable<uint8_t> (BOOL) by symbol name -------------
		{
			AdsVariable<uint8_t> flag(*dev, "MAIN.byFlag");
			const uint8_t f = flag;
			checkEq(static_cast<long>(f), 1L,
				"AdsVariable<BOOL> read MAIN.byFlag == 1");
		}

		// ---- AdsVariable by index group/offset (trivial handle) -----
		{
			// Handle 1 == first added symbol == MAIN.nCounter.
			AdsVariable<int32_t> byHandle(*dev,
						      ADSIGRP_SYM_VALBYHND, 1u);
			const int32_t v = byHandle;
			checkEq(static_cast<long>(v), 42L,
				"AdsVariable<DINT> via 0xF005 handle 1");
		}

		// ---- GetTimeout / SetTimeout (AdsSyncGet/SetTimeoutEx) -------
		{
			const uint32_t original = dev->GetTimeout();
			dev->SetTimeout(1234);
			checkEq(static_cast<long>(dev->GetTimeout()), 1234L,
				"SetTimeout(1234) / GetTimeout round-trip");
			dev->SetTimeout(original);
		}

		// ---- AdsNotification (OO) ONCHA push on a DINT --------------
		{
			resetNotifyState();
			AdsNotificationAttrib attrib = {};
			attrib.cbLength = sizeof(int32_t);
			attrib.nTransMode = ADSTRANS_SERVERONCHA;
			// nMaxDelay / nCycleTime stay 0 (= {}) for ONCHA.
			AdsNotification notif(*dev, "MAIN.nCounter", attrib,
					      notifyCallback, kNotifyHSentinel);
			{
				AdsVariable<int32_t> counter(*dev,
							     "MAIN.nCounter");
				counter = 99; // triggers the ONCHA push
			}
			check(waitForPushes(1, std::chrono::milliseconds(5000)),
			      "AdsNotification ONCHA push received");
			std::lock_guard<std::mutex> lock(g_notify.mu);
			check(g_notify.lastCbSampleSize == sizeof(int32_t),
			      "push sample size == 4");
			int32_t sample = 0;
			for (uint32_t i = 0;
			     i < sizeof(sample) && i < g_notify.lastSampleLen;
			     ++i) {
				sample |=
					static_cast<int32_t>(g_notify.lastSample[i])
					<< (8 * i);
			}
			check(sample == 99, "push sample == 99");
		} // ~AdsNotification releases symbol handle + notification
		check(true, "AdsNotification RAII teardown reached");
	} catch (const AdsException &e) {
		printf("ADS-FAIL: 0x%lx\n", e.errorCode);
		return 1;
	}

	printf(failures ? "RESULT: FAIL (%d)\n" : "RESULT: OK\n", failures);
	return failures ? 1 : 0;
}