// SPDX-License-Identifier: MIT
//
// plc_bench.cpp — the AdsLib half of the real-PLC benchmark
// (roadmap: release tooling & verification).
//
// Measures the C++ AdsLib client against the live PLC through
// the Go router tunnel, with the same cells as the Go side
// (integration/realtc/realplc_bench_test.go):
//
//   deviceinfo  READ_DEVICE_INFO
//   state       READ_STATE
//   read_name   READ_WRITE 0xF004, NUL name  (Go ReadByNameInto)
//   read_hnd    READ 0xF005, handle in offset (Go ReadByHandle)
//
// Read-only: no writes, no notifications, no control commands.
// One connection, concurrency 1 — the Go side is synchronous
// (one outstanding request per client), so this is the honest
// comparison point.
//
// Usage:
//   plc_bench <gateway> <plcNetId> <symbol> <warmupMs> \
//             <measuredMs> <outFile>
//
// Writes the same CSV as bench_client:
//   client,command,size,concurrency,ops_per_sec,p50_us,p99_us,errors
//
// Frame shapes mirror bench_client.cpp (AdsLib C API wire parity).
// The symbol size is probed via 0xF009 at setup and clamped like
// the Go side's readSize (0 or >64 → 1).

#include "AdsLib.h"
#include "AdsDef.h" // make_AmsNetId, AmsAddr
#include "AmsRouter.h"
#include "AmsHeader.h" // AoERequestHeader, AoEReadWriteReqHeader
#include "GatewayConfig.h"

#include <algorithm>
#include <chrono>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <memory>
#include <string>
#include <vector>

using Clock = std::chrono::steady_clock;

static const uint32_t kIGrpSymHndByName    = 0xF003;
static const uint32_t kIGrpSymValByName    = 0xF004;
static const uint32_t kIGrpSymValByHnd     = 0xF005;
static const uint32_t kIGrpSymInfoByNameEx = 0xF009;
static const uint32_t kSymbolInfoReadSize  = 1 << 16;

struct Cell {
	std::string name;
	long long ops = 0;
	long long errs = 0;
	std::vector<double> lat; // measured-phase latencies (us)
};

struct Bench {
	std::unique_ptr<AmsRouter> router;
	uint16_t port = 0;
	AmsAddr addr{};
	std::vector<uint8_t> buf;   // symbol-sized read buffer
	std::vector<uint8_t> info;  // 0xF009 scratch
	uint32_t handle = 0;
	uint32_t size = 1;
	std::string symbol;
};

// --- frame helpers (bench_client.cpp shapes) ---

static long ReadReq(Bench &b, uint32_t group, uint32_t offset,
		    uint32_t size, void *buf, uint32_t *bytesRead)
{
	AmsRequest request{b.addr, b.port, AoEHeader::READ, size, buf,
			   bytesRead, sizeof(AoERequestHeader)};
	request.frame.prepend(AoERequestHeader{group, offset, size});
	return b.router->AdsRequest(request);
}

static long ReadWriteReq(Bench &b, uint32_t group, uint32_t offset,
			 uint32_t readLen, void *readBuf, uint32_t writeLen,
			 const void *writeData, uint32_t *bytesRead)
{
	AmsRequest request{b.addr, b.port, AoEHeader::READ_WRITE, readLen,
			   readBuf, bytesRead,
			   sizeof(AoEReadWriteReqHeader) + writeLen};
	if (writeLen) {
		request.frame.prepend(writeData, writeLen);
	}
	request.frame.prepend(
		AoEReadWriteReqHeader{group, offset, readLen, writeLen});
	return b.router->AdsRequest(request);
}

// --- the cells (one per Go benchmark) ---

static long OpDeviceinfo(Bench &b)
{
	struct Resp {
		AdsVersion version;
		char name[16];
	} resp;
	AmsRequest request{b.addr, b.port, AoEHeader::READ_DEVICE_INFO,
			   sizeof(resp), &resp};
	return b.router->AdsRequest(request);
}

static long OpState(Bench &b)
{
	uint16_t buffer[2];
	AmsRequest request{b.addr, b.port, AoEHeader::READ_STATE,
			   sizeof(buffer), buffer};
	return b.router->AdsRequest(request);
}

// Go's ReadByNameInto rides CmdReadWrite with the NUL-terminated
// name as write data (client/read.go); the real PLC rejects the
// plain-READ name-tail shape.
static long OpReadName(Bench &b)
{
	uint32_t read = 0;
	std::vector<uint8_t> nameNul(b.symbol.begin(), b.symbol.end());
	nameNul.push_back(0);
	return ReadWriteReq(b, kIGrpSymValByName, 0, b.size, b.buf.data(),
			    static_cast<uint32_t>(nameNul.size()),
			    nameNul.data(), &read);
}

// Go's ReadByHandle is a plain READ 0xF005 with the handle in the
// offset field (client/read.go ReadByHandle → c.Read).
static long OpReadHnd(Bench &b)
{
	uint32_t read = 0;
	return ReadReq(b, kIGrpSymValByHnd, b.handle, b.size, b.buf.data(),
		       &read);
}

// --- setup ---

// Probes the symbol size via 0xF009 and resolves the handle via
// 0xF003, outside any measured window. Returns 0 on success.
static long Setup(Bench &b, const std::string &gateway,
		  const AmsNetId &plcNetId, const std::string &symbol)
{
	b.symbol = symbol;
	b.router.reset(new AmsRouter());
	const long routeSt = b.router->AddRoute(
		plcNetId, bhf::ads::GatewayConfig(gateway));
	if (routeSt) {
		fprintf(stderr, "plc_bench: AddRoute failed: %ld\n",
			routeSt);
		return routeSt;
	}
	b.port = b.router->OpenPort();
	if (!b.port) {
		fprintf(stderr, "plc_bench: OpenPort failed\n");
		return -1;
	}
	b.addr.netId = plcNetId;
	b.addr.port = 851;

	// Symbol size: 0xF009 rides CmdReadWrite with the NUL-
	// terminated name as write data (client/symbol.go
	// ReadSymbol); the real PLC rejects plain READ 0xF009
	// with 0x701. Entry Size sits at byte offset 12
	// (ads/symbol.go parseSymbolEntry), clamped like readSize.
	b.info.resize(kSymbolInfoReadSize);
	const std::vector<uint8_t> nameTail(symbol.begin(),
					   symbol.end());
	std::vector<uint8_t> nameNul = nameTail;
	nameNul.push_back(0);
	uint32_t read = 0;
	const long st = ReadWriteReq(b, kIGrpSymInfoByNameEx, 0,
				     kSymbolInfoReadSize, b.info.data(),
				     static_cast<uint32_t>(nameNul.size()),
				     nameNul.data(), &read);
	if (st) {
		fprintf(stderr, "plc_bench: 0xF009 failed: %ld\n", st);
		return st;
	}
	if (read < 16) {
		return -2;
	}
	uint32_t symSize = static_cast<uint32_t>(b.info[12]) |
			   (static_cast<uint32_t>(b.info[13]) << 8) |
			   (static_cast<uint32_t>(b.info[14]) << 16) |
			   (static_cast<uint32_t>(b.info[15]) << 24);
	b.size = (symSize == 0 || symSize > 64) ? 1 : symSize;
	b.buf.resize(b.size);

	// Handle: READ_WRITE 0xF003, NUL-terminated name → handle
	// (Go CreateHandle sends name + NUL; the real PLC is
	// verified against that shape).
	uint32_t handle = 0;
	const long hSt = ReadWriteReq(b, kIGrpSymHndByName, 0, 4, &handle,
				      static_cast<uint32_t>(nameNul.size()),
				      nameNul.data(), &read);
	if (hSt) {
		fprintf(stderr, "plc_bench: 0xF003 failed: %ld\n", hSt);
		return hSt;
	}
	b.handle = handle;
	return 0;
}

// --- measurement ---

static double Percentile(std::vector<double> v, double q)
{
	if (v.empty()) {
		return 0;
	}
	const size_t i = static_cast<size_t>(q * (v.size() - 1));
	std::sort(v.begin(), v.end());
	return v[i];
}

// Runs one cell: warmup window (unrecorded), then a measured
// window recording per-op latency. Fills the Cell stats.
static void RunCell(Bench &b, Cell &cell,
		    long (*op)(Bench &),
		    std::chrono::milliseconds warmup,
		    std::chrono::milliseconds measured)
{
	auto phase = [&](Clock::time_point deadline, bool record) {
		while (Clock::now() < deadline) {
			const auto t0 = Clock::now();
			const long st = op(b);
			const double us = std::chrono::duration<double,
				std::micro>(Clock::now() - t0).count();
			if (st) {
				cell.errs++;
			} else {
				cell.ops++;
				if (record) {
					cell.lat.push_back(us);
				}
			}
		}
	};
	phase(Clock::now() + warmup, false);
	phase(Clock::now() + measured, true);
}

int main(int argc, char **argv)
{
	if (argc != 7) {
		fprintf(stderr,
			"usage: %s <gateway> <plcNetId> <symbol> "
			"<warmupMs> <measuredMs> <outFile>\n",
			argv[0]);
		return 2;
	}
	const std::string gateway = argv[1];
	const AmsNetId plcNetId = make_AmsNetId(argv[2]);
	const std::string symbol = argv[3];
	const long warmupMs = atol(argv[4]);
	const long measuredMs = atol(argv[5]);
	const std::string outFile = argv[6];

	Bench b;
	const long st = Setup(b, gateway, plcNetId, symbol);
	if (st) {
		fprintf(stderr, "plc_bench: setup failed: %ld\n", st);
		return 1;
	}
	fprintf(stderr,
		"plc_bench: symbol %s size %u handle %u\n",
		symbol.c_str(), b.size, b.handle);

	const auto warmup = std::chrono::milliseconds(warmupMs);
	const auto measured = std::chrono::milliseconds(measuredMs);

	struct Entry {
		const char *name;
		long (*op)(Bench &);
	};
	const Entry cells[] = {
		{"deviceinfo", OpDeviceinfo},
		{"state", OpState},
		{"read_name", OpReadName},
		{"read_hnd", OpReadHnd},
	};

	FILE *out = fopen(outFile.c_str(), "w");
	if (!out) {
		fprintf(stderr, "plc_bench: cannot write %s\n",
			outFile.c_str());
		return 1;
	}
	fprintf(out, "client,command,size,concurrency,ops_per_sec,"
		     "p50_us,p99_us,errors\n");
	for (const auto &c : cells) {
		Cell cell;
		cell.name = c.name;
		const auto t0 = Clock::now();
		RunCell(b, cell, c.op, warmup, measured);
		const double secs = std::chrono::duration<double>(
			Clock::now() - t0).count();
		const double opsPerSec =
			secs > 0 ? cell.ops / secs : 0;
		fprintf(out, "cxx,%s,%u,1,%.1f,%.1f,%.1f,%lld\n",
			cell.name.c_str(), b.size, opsPerSec,
			Percentile(cell.lat, 0.50),
			Percentile(cell.lat, 0.99), cell.errs);
		fprintf(stderr,
			"plc_bench: %s ops=%lld errs=%lld p50=%.1fus\n",
			cell.name.c_str(), cell.ops, cell.errs,
			Percentile(cell.lat, 0.50));
	}
	fclose(out);
	fprintf(stderr, "plc_bench: wrote %s\n", outFile.c_str());
	return 0;
}