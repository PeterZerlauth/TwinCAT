// SPDX-License-Identifier: MIT
//
// tls_client — drives the **original C++ AdsLib** over **Secure ADS (TLS)**
// against the Go router's TLS endpoint.
//
// Topology (mirrors production Secure ADS, where the router terminates TLS
// and forwards plain AMS to the device):
//
//   tls_client ──(TLS route: target-netid -> gateway)──> Go router (:tls-port)
//                                                              │ plain AMS
//                                                              v
//                                                        Go server (:851)
//
// The TlsConfig is SELF_SIGNED: the client presents its own self-signed
// certificate and pins the router's by SHA-256 fingerprint (AdsLib's
// CheckFingerprint). Optional username/password exercise the S4 credential
// exchange: AdsLib then sets FLAG_FORCE_PWD_CHECK, and the target may refuse.
//
// Everything rides AdsDevice, so the route is added by the constructor
// (dial, TLS handshake, fingerprint pin, TlsConnectInfo exchange) and all
// requests flow through the TlsSocket as headerless secure frames.
//
// Output lines the Go harness greps:
//   ROUTE-FAIL: 0x<code>   route establishment (or port open) failed
//   ADS-FAIL: 0x<code>     a request after the route was up failed
//   DEVICE-NAME / DEVICE-VERSION / STATE / READ / READBACK
//
// Exit codes: 0 on success, 1 on any failure, 2 on bad usage.

#include "AdsLib.h"
#include "AdsDef.h" // make_AmsNetId
#include "AdsDevice.h"
#include "GatewayConfig.h"

#include <cstdint>
#include <cstdio>
#include <memory>
#include <string>

namespace {

// AMS index groups used by the test (ADSIGRP_* from AdsDef.h).
constexpr uint32_t kIdxGrpSymValByName = 0xF004; // READ_WRITE: name -> value
constexpr uint32_t kServerPort = 851;	      // the Go server's AMS port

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
	if (argc < 5) {
		fprintf(stderr,
			"usage: %s <target-netid a.b.c.d.e.f> <gateway-host:port>\n"
			"       <client-cert.pem> <target-fingerprint-hex> [username password]\n",
			argv[0]);
		return 2;
	}
	const std::string netIdStr = argv[1];
	const std::string gateway = argv[2];
	const std::string certFile = argv[3];
	const std::string fingerprint = argv[4];

	const AmsNetId targetNetId = make_AmsNetId(netIdStr);
	if (!static_cast<bool>(targetNetId)) {
		fprintf(stderr, "bad netid: %s\n", netIdStr.c_str());
		return 2;
	}

	bhf::ads::GatewayConfig gw(gateway);
	gw.tls.mode = bhf::ads::TlsConfig::Mode::SELF_SIGNED;
	gw.tls.certFile = certFile;
	gw.tls.fingerprint = fingerprint;
	if (argc > 6) {
		gw.tls.username = argv[5];
		gw.tls.password = argv[6];
	}

	// ---- add the TLS route and open a port (constructor) ----------------
	std::unique_ptr<AdsDevice> dev;
	try {
		dev.reset(new AdsDevice(gw, targetNetId, kServerPort));
	} catch (const AdsException &e) {
		// Dial, TLS handshake, fingerprint pin or the
		// TlsConnectInfo exchange failed.
		printf("ROUTE-FAIL: 0x%lx\n", e.errorCode);
		return 1;
	}
	check(true, "TLS route + port open");

	try {
		// ---- READ_DEVICE_INFO ------------------------------------------
		const DeviceInfo info = dev->GetDeviceInfo();
		printf("DEVICE-NAME: %.*s\n",
		       static_cast<int>(DEVICE_NAME_LENGTH), info.name);
		printf("DEVICE-VERSION: v%u.%u b%u\n", info.version.version,
		       info.version.revision, info.version.build);

		// ---- READ_STATE --------------------------------------------------
		const AdsDeviceState st = dev->GetState();
		printf("STATE: ads=%u dev=%u\n", static_cast<unsigned>(st.ads),
		       static_cast<unsigned>(st.device));

		// ---- read a DINT symbol by name (READ_WRITE 0xF004) -------------
		// AdsLib sends the name without a trailing NUL; the Go
		// server tolerates both conventions.
		{
			const std::string name = "MAIN.nCounter";
			int32_t value = 0;
			uint32_t bytesRead = 0;
			const long res = dev->ReadWriteReqEx2(kIdxGrpSymValByName, 0,
							      sizeof(value), &value,
							      name.size(), name.data(),
							      &bytesRead);
			checkEq(res, 0, "read MAIN.nCounter by name (READ_WRITE 0xF004)");
			check(bytesRead == sizeof(value), "by-name read byte count");
			check(value == 42, "MAIN.nCounter == 42");
			printf("READ: %d\n", value);
		}

		// ---- write by name (name + NUL + value) and read back -----------
		{
			const std::string name = "MAIN.nCounter";
			const int32_t value = 7;
			std::string payload;
			payload.append(name);
			payload.push_back('\0');
			payload.append(reinterpret_cast<const char *>(&value),
				       sizeof(value));
			const long wRes = dev->WriteReqEx(kIdxGrpSymValByName, 0,
							  payload.size(), payload.data());
			checkEq(wRes, 0, "write MAIN.nCounter by name (0xF004)");
			if (wRes == 0) {
				int32_t readBack = 0;
				uint32_t bytesRead = 0;
				const long rRes =
					dev->ReadWriteReqEx2(kIdxGrpSymValByName, 0,
							     sizeof(readBack), &readBack,
							     name.size(), name.data(),
							     &bytesRead);
				checkEq(rRes, 0, "read back after write-by-name");
				check(readBack == value, "write-by-name value read back");
				printf("READBACK: %d\n", readBack);
			}
		}
	} catch (const AdsException &e) {
		printf("ADS-FAIL: 0x%lx\n", e.errorCode);
		return 1;
	}

	printf(failures ? "RESULT: FAIL (%d)\n" : "RESULT: OK\n", failures);
	return failures ? 1 : 0;
}