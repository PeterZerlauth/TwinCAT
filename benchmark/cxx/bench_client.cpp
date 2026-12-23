// SPDX-License-Identifier: MIT
//
// bench_client.cpp — the AdsLib half of the phase-4 benchmark.
//
// It walks exactly the same command sequence as the Go side
// (benchmark/sweep.go), over the same loopback router, with the same
// wire frames, and writes one CSV row per cell:
//
//   client,command,size,concurrency,ops_per_sec,p50_us,p99_us,errors
//
// The Go driver (benchmark/main.go) starts the router + server, runs the
// Go sweep, then execs this binary against the same fixture and merges the
// two tables. Arguments:
//
//   bench_client <gateway> <routerNetId> <serverPort> <blobFile> \
//                <warmupMs> <measuredMs> <outFile>
//
// Wire-parity notes (see benchmark/README.md for the full table):
//
//   - Every request goes through an explicit AmsRequest frame built the
//     same way the AdsLib C API builds it (standalone/AdsLib.cpp), so the
//     bytes on the wire are identical to the Go client's — including the
//     two commands the public C API cannot express: READ 0xF004/0xF009
//     with a name tail (the AoE size field and the tail share one frame,
//     which AdsSyncReadReqEx2 conflates with the buffer length).
//   - Each worker owns its own AmsRouter instance (hence its own TCP
//     connection and AMS port). The Go router restores a client's claimed
//     port on notification pushes with a per-connection "last ADD wins"
//     slot (router/dispatch.go recordPushPort — AdsLib's documented
//     one-port-per-connection model), so one connection per worker is what
//     makes push delivery correct at concurrency > 1. It also mirrors the
//     Go side, where every worker dials its own client connection.
//   - AdsLib allows one in-flight request per port (AmsConnection::Reserve
//     CAS), so a shared port would serialize the workers; per-worker ports
//     are the honest concurrency model.

#include "AdsLib.h"
#include "AdsDef.h" // make_AmsNetId, AmsAddr, AdsNotificationAttrib, ADSTRANS_*
#include "AmsRouter.h"
#include "AmsHeader.h" // AoERequestHeader, AoEReadWriteReqHeader, AdsAddDeviceNotificationRequest, AdsWriteCtrlRequest
#include "AdsNotification.h"
#include "GatewayConfig.h"
#include "Log.h"

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <fstream>
#include <map>
#include <memory>
#include <set>
#include <string>
#include <thread>
#include <vector>

using Clock = std::chrono::steady_clock;

// ---------------------------------------------------------------------------
// Fixture constants — mirror benchmark/main.go and benchmark/sweep.go.
// ---------------------------------------------------------------------------

static const uint32_t kIGrpSymHndByName    = 0xF003;
static const uint32_t kIGrpSymValByName    = 0xF004;
static const uint32_t kIGrpSymValByHnd     = 0xF005;
static const uint32_t kIGrpSymInfoByNameEx = 0xF009;
static const uint32_t kIGrpSymDownload     = 0xF00A;
static const uint32_t kIGrpSymUpload       = 0xF00B;
static const uint32_t kIGrpSymUploadInfo   = 0xF00C;

// The 0xF009 read size the Go client uses (client/symbol.go
// symbolInfoReadSize); the server clamps to the real entry length.
static const uint32_t kSymbolInfoReadSize = 1 << 16;

static const std::vector<int> kSizes = {1, 64, 1024, 65536, 1048576};
static const std::vector<int> kConcurrencies = {1, 4, 16, 64};

static const char *const kFixedCommands[] = {
	"deviceinfo", "state", "control", "hnd_by_name", "syminfo",
	"list", "dtypes", "download", "notify",
};
static const char *const kSizeCommands[] = {
	"read_hnd", "write_hnd", "rw_hnd", "read_name", "write_name",
};

static const char *const kNotifySymbol = "BENCH.i32";

// Notification cycle times in the wire's 100ns units (client/notify.go
// converts time.Duration the same way). The server floors SERVERCYCLE at
// 10000 (1ms); the churn command uses 10ms to keep the ADD/DEL light.
static const uint32_t kNotifyCycle = 100000; // 10 ms
static const uint32_t kPushCycle   = 10000;  // 1 ms (server floor)

// ---------------------------------------------------------------------------
// Shared immutable state (built once in main, read-only afterwards).
// ---------------------------------------------------------------------------

// makePayload mirrors benchmark/sweep.go: the deterministic byte pattern
// every write command writes, identical on both clients.
static std::vector<uint8_t> MakePayload(int size)
{
	std::vector<uint8_t> p(size);
	for (int i = 0; i < size; ++i) {
		p[i] = static_cast<uint8_t>(i * 7 + 13);
	}
	return p;
}

static std::string BenchNameForSize(int size)
{
	return "BENCH.size" + std::to_string(size);
}

struct SharedState {
	std::vector<uint8_t> downloadBlob;                                    // 0xF00A payload
	std::map<int, std::vector<uint8_t> > payloads;                        // size → write payload
	std::map<int, std::vector<uint8_t> > writeNamePayloads;               // size → name+NUL+payload
	std::vector<uint8_t> notifyWriteNamePayload;                          // kNotifySymbol variant
};

static SharedState g_shared;

// ---------------------------------------------------------------------------
// Push statistics (notify_push cells): one slot per worker, filled by the
// AdsLib dispatcher callback thread, read by the worker thread at teardown.
// ---------------------------------------------------------------------------

struct PushStats {
	std::atomic<bool> recording{false};
	bool recordingSeen = false; // set once the window opened (for interval baseline)
	std::mutex mu;
	long long count = 0;
	uint64_t lastNs = 0;
	std::vector<double> lat; // inter-push intervals, µs
};

static PushStats g_pushStats[64]; // max concurrency

// The notification callback: runs on AdsLib's per-port dispatcher thread.
// hUser carries the worker index. Only counts while the cell's measured
// window is open (recording), mirroring the Go side's record-during-window
// channel drain.
static void PushCallback(const AmsAddr *, const AdsNotificationHeader *,
			 uint32_t hUser)
{
	if (hUser >= 64) {
		return;
	}
	PushStats &st = g_pushStats[hUser];
	if (!st.recording.load(std::memory_order_relaxed)) {
		return;
	}
	const uint64_t now = static_cast<uint64_t>(
		std::chrono::duration_cast<std::chrono::nanoseconds>(
			Clock::now().time_since_epoch()).count());
	std::lock_guard<std::mutex> lock(st.mu);
	st.count++;
	if (st.lastNs != 0) {
		st.lat.push_back(static_cast<double>(now - st.lastNs) / 1000.0);
	}
	st.lastNs = now;
}

// No-op callback for the notify churn command's transient registrations
// (the ADD/DEL pair is what is measured, not the samples).
static void NoopCallback(const AmsAddr *, const AdsNotificationHeader *,
			 uint32_t)
{
}

// ---------------------------------------------------------------------------
// Worker: one AmsRouter (own TCP conn + own AMS port) + scratch buffers.
// Created and destroyed entirely on its worker thread.
// ---------------------------------------------------------------------------

struct Worker {
	std::unique_ptr<AmsRouter> router;
	uint16_t port = 0;
	AmsAddr addr{}; // server address; AmsRequest holds a reference to it

	std::vector<uint8_t> readBuf; // largest swept payload (+ slack)
	std::vector<uint8_t> infoBuf; // 0xF009 / 0xF00C scratch
	std::vector<uint8_t> blobBuf; // 0xF00B blob scratch

	std::map<std::string, uint32_t> handles; // resolved at setup, outside windows

	// notify_push registration
	uint32_t hNotify = 0;
	int pushIndex = -1;

	// per-worker measurement accumulators (merged after each phase)
	long long ops = 0;
	long long errs = 0;
	std::vector<double> lat;
};

// ---------------------------------------------------------------------------
// Frame helpers — each mirrors the corresponding AdsLib C API internal
// (standalone/AdsLib.cpp) byte for byte, but against our own router.
// ---------------------------------------------------------------------------

// Plain READ (AdsSyncReadReqEx2 shape): AoERequestHeader{group,offset,size}
// only; the response data lands in buf, bytesRead gets the data length.
static long ReadReq(Worker &w, uint32_t group, uint32_t offset, uint32_t size,
		    void *buf, uint32_t *bytesRead)
{
	AmsRequest request{w.addr, w.port, AoEHeader::READ, size, buf,
			   bytesRead, sizeof(AoERequestHeader)};
	request.frame.prepend(AoERequestHeader{group, offset, size});
	return w.router->AdsRequest(request);
}

// READ with a name tail (the shape AdsSyncReadReqEx2 cannot express: the
// public API conflates the AoE size field with the buffer length). Used
// for 0xF004 read-by-name and 0xF009 symbol-info reads.
static long ReadTail(Worker &w, uint32_t group, uint32_t offset, uint32_t size,
		     void *buf, uint32_t *bytesRead, const void *tail,
		     size_t tailLen)
{
	AmsRequest request{w.addr, w.port, AoEHeader::READ, size, buf,
			   bytesRead, sizeof(AoERequestHeader) + tailLen};
	if (tailLen) {
		request.frame.prepend(tail, tailLen);
	}
	request.frame.prepend(AoERequestHeader{group, offset, size});
	return w.router->AdsRequest(request);
}

// WRITE (AdsSyncWriteReqEx shape): header + payload, no response data.
static long WriteReq(Worker &w, uint32_t group, uint32_t offset, uint32_t len,
		     const void *data)
{
	AmsRequest request{w.addr, w.port, AoEHeader::WRITE, 0, nullptr,
			   nullptr, sizeof(AoERequestHeader) + len};
	if (len) {
		request.frame.prepend(data, len);
	}
	request.frame.prepend(AoERequestHeader{group, offset, len});
	return w.router->AdsRequest(request);
}

// READ_WRITE (AdsSyncReadWriteReqEx2 shape): AoEReadWriteReqHeader +
// writeData; the response data lands in readBuf.
static long ReadWriteReq(Worker &w, uint32_t group, uint32_t offset,
			 uint32_t readLen, void *readBuf, uint32_t writeLen,
			 const void *writeData, uint32_t *bytesRead)
{
	AmsRequest request{w.addr, w.port, AoEHeader::READ_WRITE, readLen,
			   readBuf, bytesRead,
			   sizeof(AoEReadWriteReqHeader) + writeLen};
	if (writeLen) {
		request.frame.prepend(writeData, writeLen);
	}
	request.frame.prepend(
		AoEReadWriteReqHeader{group, offset, readLen, writeLen});
	return w.router->AdsRequest(request);
}

static uint32_t LittleEndianU32(const uint8_t *p)
{
	return static_cast<uint32_t>(p[0]) |
	       (static_cast<uint32_t>(p[1]) << 8) |
	       (static_cast<uint32_t>(p[2]) << 16) |
	       (static_cast<uint32_t>(p[3]) << 24);
}

// ---------------------------------------------------------------------------
// Worker setup / teardown.
// ---------------------------------------------------------------------------

static long ResolveHandle(Worker &w, const std::string &name,
			  uint32_t *handle)
{
	uint32_t read = 0;
	const long st = ReadWriteReq(w, kIGrpSymHndByName, 0, 4, handle,
				     static_cast<uint32_t>(name.size()),
				     name.data(), &read);
	return st;
}

// Builds the worker's router + port and resolves every benchmark handle.
// Runs on the worker thread, outside any measured window. Returns 0 on
// success; a nonzero return means the worker could not start (the cell
// counts it as an error, like the Go side's worker-start failure).
static long SetupWorker(Worker &w, const std::string &gateway,
			const AmsNetId &serverNetId, uint16_t serverPort)
{
	w.router.reset(new AmsRouter());
	const long routeSt = w.router->AddRoute(
		serverNetId, bhf::ads::GatewayConfig(gateway));
	if (routeSt) {
		return routeSt;
	}
	w.port = w.router->OpenPort();
	if (!w.port) {
		return -1;
	}
	w.addr.netId = serverNetId;
	w.addr.port = serverPort;

	w.readBuf.resize(static_cast<size_t>(kSizes.back()) + 64);
	w.infoBuf.resize(kSymbolInfoReadSize);
	w.blobBuf.resize(1 << 16);

	// Resolve every benchmark symbol up front (insertion order on the
	// server makes these deterministic; resolving anyway keeps the client
	// honest and mirrors the Go side's setup-time GetHandle calls).
	std::vector<std::string> names{kNotifySymbol};
	for (int size : kSizes) {
		names.push_back(BenchNameForSize(size));
	}
	for (const auto &name : names) {
		uint32_t h = 0;
		const long st = ResolveHandle(w, name, &h);
		if (st) {
			return st;
		}
		w.handles[name] = h;
	}
	return 0;
}

static void TeardownWorker(Worker &w)
{
	// Unregister a live notification first (sends the DEL frame);
	// ClosePort would otherwise erase the dispatcher and send it anyway,
	// but the explicit call keeps the churn/push teardown identical.
	if (w.hNotify != 0) {
		w.router->DelNotification(w.port, &w.addr, w.hNotify);
		w.hNotify = 0;
	}
	if (w.port) {
		w.router->ClosePort(w.port);
		w.port = 0;
	}
	// Destroying the router closes the TCP connection (AmsConnection's
	// destructor waits briefly for the receiver thread); doing this on the
	// worker thread lets the waits of concurrent workers overlap.
	w.router.reset();
}

// ---------------------------------------------------------------------------
// The operations. Each returns the ADS status (0 = success), exactly the
// wire sequence the Go opFactory builds (benchmark/sweep.go).
// ---------------------------------------------------------------------------

static long OpDeviceinfo(Worker &w)
{
	// AdsSyncReadDeviceInfoReqEx shape: {AdsVersion, 16-byte name}.
	struct Resp {
		AdsVersion version;
		char name[16];
	} resp;
	AmsRequest request{w.addr, w.port, AoEHeader::READ_DEVICE_INFO,
			   sizeof(resp), &resp};
	return w.router->AdsRequest(request);
}

static long OpState(Worker &w)
{
	uint16_t buffer[2];
	AmsRequest request{w.addr, w.port, AoEHeader::READ_STATE,
			   sizeof(buffer), buffer};
	return w.router->AdsRequest(request);
}

static long OpControl(Worker &w)
{
	// client.State{AdsState: RUN} → WriteControlRequest{5, 0, no data}.
	AmsRequest request{w.addr, w.port, AoEHeader::WRITE_CONTROL, 0,
			   nullptr, nullptr, sizeof(AdsWriteCtrlRequest)};
	request.frame.prepend(AdsWriteCtrlRequest{5, 0, 0});
	return w.router->AdsRequest(request);
}

static long OpHndByName(Worker &w)
{
	// READ_WRITE 0xF003: name → handle (Go: c.ReadWrite(0xF003,0,4,name)).
	uint32_t handle = 0, read = 0;
	return ReadWriteReq(w, kIGrpSymHndByName, 0, 4, &handle,
			    static_cast<uint32_t>(strlen(kNotifySymbol)),
			    kNotifySymbol, &read);
}

static long OpSyminfo(Worker &w)
{
	// READ 0xF009 with the name tail (Go: c.SymbolInfoRaw).
	uint32_t read = 0;
	return ReadTail(w, kIGrpSymInfoByNameEx, 0, kSymbolInfoReadSize,
			w.infoBuf.data(), &read, kNotifySymbol,
			strlen(kNotifySymbol));
}

// One list operation = 0xF00C info + 0xF00B blob (two round-trips, like
// the Go side). Returns the blob size in *blobSize on success.
static long OpList(Worker &w, uint32_t *blobSize)
{
	uint32_t read = 0;
	const long st = ReadReq(w, kIGrpSymUploadInfo, 0, 8, w.infoBuf.data(),
				&read);
	if (st || read < 8) {
		return st ? st : -1;
	}
	*blobSize = LittleEndianU32(w.infoBuf.data() + 4);
	if (*blobSize > w.blobBuf.size()) {
		w.blobBuf.resize(*blobSize);
	}
	read = 0;
	return ReadReq(w, kIGrpSymUpload, 0, *blobSize, w.blobBuf.data(),
		       &read);
}

static long OpDownload(Worker &w)
{
	// WRITE 0xF00A with the shared blob (idempotent on the server).
	return WriteReq(w, kIGrpSymDownload, 0,
			static_cast<uint32_t>(g_shared.downloadBlob.size()),
			g_shared.downloadBlob.data());
}

// The notify churn command: 0xF009 preflight (like the Go client's
// SymbolInfo inside Notifications) + ADD 0x06 + DEL 0x07. The sample size
// comes from the preflight entry's Size field, exactly like the Go client.
static long OpNotify(Worker &w)
{
	uint32_t read = 0;
	const long st = ReadTail(w, kIGrpSymInfoByNameEx, 0,
				 kSymbolInfoReadSize, w.infoBuf.data(), &read,
				 kNotifySymbol, strlen(kNotifySymbol));
	if (st) {
		return st;
	}
	if (read < 30) {
		return -1; // short entry
	}
	const uint32_t symbolHandle = w.handles[kNotifySymbol];
	const uint32_t cbSample = LittleEndianU32(w.infoBuf.data() + 12);
	if (cbSample == 0) {
		return -1;
	}

	uint32_t hNotify = 0;
	uint32_t respBuf = 0; // ADD response: {Result} header + 4-byte handle
	AmsRequest request{w.addr, w.port, AoEHeader::ADD_DEVICE_NOTIFICATION,
			   sizeof(respBuf), &respBuf, nullptr,
			   sizeof(AdsAddDeviceNotificationRequest)};
	request.frame.prepend(AdsAddDeviceNotificationRequest{
		kIGrpSymValByHnd, symbolHandle, cbSample,
		ADSTRANS_SERVERCYCLE, 0, kNotifyCycle});
	auto notify = std::make_shared<Notification>(NoopCallback, 0, cbSample,
						     w.addr, w.port);
	const long addSt =
		w.router->AddNotification(request, &hNotify, notify);
	if (addSt) {
		return addSt;
	}
	return w.router->DelNotification(w.port, &w.addr, hNotify);
}

static long OpReadHnd(Worker &w, int size)
{
	uint32_t read = 0;
	return ReadReq(w, kIGrpSymValByHnd, w.handles[BenchNameForSize(size)],
		       static_cast<uint32_t>(size), w.readBuf.data(), &read);
}

static long OpWriteHnd(Worker &w, int size)
{
	const auto &payload = g_shared.payloads[size];
	return WriteReq(w, kIGrpSymValByHnd,
			w.handles[BenchNameForSize(size)],
			static_cast<uint32_t>(payload.size()),
			payload.data());
}

static long OpRwHnd(Worker &w, int size)
{
	const auto &payload = g_shared.payloads[size];
	uint32_t read = 0;
	return ReadWriteReq(w, kIGrpSymValByHnd,
			    w.handles[BenchNameForSize(size)],
			    static_cast<uint32_t>(size), w.readBuf.data(),
			    static_cast<uint32_t>(payload.size()),
			    payload.data(), &read);
}

static long OpReadName(Worker &w, int size)
{
	const std::string name = BenchNameForSize(size);
	uint32_t read = 0;
	// READ 0xF004 with the name tail, no NUL — the Go client's ReadByName
	// wire shape (the server tolerates an optional trailing NUL).
	return ReadTail(w, kIGrpSymValByName, 0, static_cast<uint32_t>(size),
			w.readBuf.data(), &read, name.data(), name.size());
}

static long OpWriteName(Worker &w, int size)
{
	const auto &payload = g_shared.writeNamePayloads[size];
	return WriteReq(w, kIGrpSymValByName, 0,
			static_cast<uint32_t>(payload.size()),
			payload.data());
}

// ---------------------------------------------------------------------------
// Cell runners.
// ---------------------------------------------------------------------------

struct CellResult {
	double opsPerSec = 0;
	double p50us = 0;
	double p99us = 0;
	long long errors = 0;
};

// Nearest-rank percentile, identical formula to the Go side
// (benchmark/sweep.go percentile).
static double Percentile(std::vector<double> &sorted, double q)
{
	if (sorted.empty()) {
		return 0;
	}
	size_t idx = static_cast<size_t>(q * static_cast<double>(sorted.size()));
	if (idx >= sorted.size()) {
		idx = sorted.size() - 1;
	}
	return sorted[idx];
}

static bool IsSizeCommand(const std::string &cmd)
{
	for (const auto *c : kSizeCommands) {
		if (cmd == c) {
			return true;
		}
	}
	return false;
}

static long RunOp(Worker &w, const std::string &cmd, int size)
{
	if (cmd == "deviceinfo") return OpDeviceinfo(w);
	if (cmd == "state") return OpState(w);
	if (cmd == "control") return OpControl(w);
	if (cmd == "hnd_by_name") return OpHndByName(w);
	if (cmd == "syminfo") return OpSyminfo(w);
	if (cmd == "download") return OpDownload(w);
	if (cmd == "notify") return OpNotify(w);
	if (cmd == "read_hnd") return OpReadHnd(w, size);
	if (cmd == "write_hnd") return OpWriteHnd(w, size);
	if (cmd == "rw_hnd") return OpRwHnd(w, size);
	if (cmd == "read_name") return OpReadName(w, size);
	if (cmd == "write_name") return OpWriteName(w, size);
	if (cmd == "list") {
		uint32_t blobSize = 0;
		return OpList(w, &blobSize);
	}
	if (cmd == "dtypes") {
		// list + client-side DataType dedup (the Go side parses the
		// full entries; the walk here validates the blob the same way
		// and collects the same set — the measurement is identical).
		uint32_t blobSize = 0;
		const long st = OpList(w, &blobSize);
		if (st) {
			return st;
		}
		std::set<uint32_t> seen;
		size_t off = 0;
		while (off + 30 <= blobSize) {
			const uint32_t entryLen =
				LittleEndianU32(w.blobBuf.data() + off);
			if (entryLen < 30 || off + entryLen > blobSize) {
				return -1;
			}
			seen.insert(LittleEndianU32(w.blobBuf.data() + off + 16));
			off += entryLen;
		}
		return off == blobSize ? 0 : -1;
	}
	return -1; // unknown command
}

// One request/response cell: conc workers, warmup window (discarded),
// measured window (ops + latencies recorded). Mirrors measureGoOps.
static CellResult RunCell(const std::string &cmd, int size, int conc,
			  const std::string &gateway,
			  const AmsNetId &serverNetId, uint16_t serverPort,
			  std::chrono::milliseconds warmup,
			  std::chrono::milliseconds measured)
{
	CellResult res;
	std::vector<std::thread> threads;
	std::vector<std::unique_ptr<Worker>> workers(conc);
	std::atomic<long long> setupErrors{0};

	for (int i = 0; i < conc; ++i) {
		workers[i].reset(new Worker());
		Worker *w = workers[i].get();
		threads.emplace_back(
			[w, &cmd, size, &gateway, serverNetId, serverPort,
			 warmup, measured, &setupErrors]() {
				const long setupSt = SetupWorker(
					*w, gateway, serverNetId, serverPort);
				if (setupSt) {
					setupErrors++;
					return;
				}

				auto runPhase = [&](
					std::chrono::time_point<Clock> deadline,
					bool record) {
					while (Clock::now() < deadline) {
						const auto t0 = Clock::now();
						const long st =
							RunOp(*w, cmd, size);
						const double us = std::chrono::duration<
							double, std::micro>(
							Clock::now() - t0)
							.count();
						if (st) {
							w->errs++;
						} else {
							w->ops++;
							if (record) {
								w->lat.push_back(us);
							}
						}
					}
				};

				runPhase(Clock::now() + warmup, false);
				runPhase(Clock::now() + measured, true);

				TeardownWorker(*w);
			});
	}
	for (auto &t : threads) {
		t.join();
	}

	long long ops = 0, errs = setupErrors.load();
	std::vector<double> lat;
	for (auto &wu : workers) {
		ops += wu->ops;
		errs += wu->errs;
		lat.insert(lat.end(), wu->lat.begin(), wu->lat.end());
	}
	res.errors = errs;
	res.opsPerSec =
		static_cast<double>(ops) / (measured.count() / 1000.0);
	std::sort(lat.begin(), lat.end());
	res.p50us = Percentile(lat, 0.50);
	res.p99us = Percentile(lat, 0.99);
	return res;
}

// One notify_push cell: every worker registers its own SERVERCYCLE
// notification (1ms floor cycle) during setup, the window just counts what
// the dispatcher callbacks deliver. Mirrors measureGoPush.
static CellResult RunPushCell(int conc, const std::string &gateway,
			      const AmsNetId &serverNetId, uint16_t serverPort,
			      std::chrono::milliseconds warmup,
			      std::chrono::milliseconds measured)
{
	CellResult res;
	std::vector<std::thread> threads;
	std::vector<std::unique_ptr<Worker>> workers(conc);
	std::atomic<long long> setupErrors{0};

	for (int i = 0; i < conc; ++i) {
		workers[i].reset(new Worker());
		Worker *w = workers[i].get();
		// Reset the slot in place: PushStats holds an atomic, so it is
		// not copy-assignable.
		{
			std::lock_guard<std::mutex> lock(g_pushStats[i].mu);
			g_pushStats[i].count = 0;
			g_pushStats[i].lastNs = 0;
			g_pushStats[i].lat.clear();
		}
		g_pushStats[i].recording.store(false, std::memory_order_relaxed);
		w->pushIndex = i;
		threads.emplace_back(
			[w, i, &gateway, serverNetId, serverPort, warmup,
			 measured, &setupErrors, &res]() {
				const long setupSt = SetupWorker(
					*w, gateway, serverNetId, serverPort);
				if (setupSt) {
					setupErrors++;
					return;
				}

				// Register: 0xF009 preflight + ADD, cbSample
				// from the entry's Size field (the Go client's
				// Notifications setup does the same).
				uint32_t read = 0;
				long st = ReadTail(*w, kIGrpSymInfoByNameEx, 0,
						   kSymbolInfoReadSize,
						   w->infoBuf.data(), &read,
						   kNotifySymbol,
						   strlen(kNotifySymbol));
				if (!st && read >= 30) {
					const uint32_t cbSample =
						LittleEndianU32(w->infoBuf.data() + 12);
					uint32_t respBuf = 0;
					AmsRequest request{
						w->addr, w->port,
						AoEHeader::ADD_DEVICE_NOTIFICATION,
						sizeof(respBuf), &respBuf,
						nullptr,
						sizeof(AdsAddDeviceNotificationRequest)};
					request.frame.prepend(
						AdsAddDeviceNotificationRequest{
							kIGrpSymValByHnd,
							w->handles[kNotifySymbol],
							cbSample,
							ADSTRANS_SERVERCYCLE, 0,
							kPushCycle});
					auto notify = std::make_shared<Notification>(
						PushCallback,
						static_cast<uint32_t>(i),
						cbSample, w->addr, w->port);
					st = w->router->AddNotification(
						request, &w->hNotify, notify);
				}
				if (st || w->hNotify == 0) {
					setupErrors++;
					TeardownWorker(*w);
					return;
				}

				// Warmup window: callbacks run but do not count.
				std::this_thread::sleep_for(warmup);

				// Measured window: open the recording flag, wait
				// the window, close it. Pushes in flight across
				// the boundary may count on either side by a
				// sample or two — inherent to push measurement.
				g_pushStats[i].recording.store(
					true, std::memory_order_relaxed);
				std::this_thread::sleep_for(measured);
				g_pushStats[i].recording.store(
					false, std::memory_order_relaxed);

				TeardownWorker(*w);
			});
	}
	for (auto &t : threads) {
		t.join();
	}

	long long count = 0;
	std::vector<double> lat;
	for (int i = 0; i < conc; ++i) {
		PushStats &st = g_pushStats[i];
		std::lock_guard<std::mutex> lock(st.mu);
		count += st.count;
		lat.insert(lat.end(), st.lat.begin(), st.lat.end());
	}
	res.errors = setupErrors.load();
	res.opsPerSec =
		static_cast<double>(count) / (measured.count() / 1000.0);
	std::sort(lat.begin(), lat.end());
	res.p50us = Percentile(lat, 0.50);
	res.p99us = Percentile(lat, 0.99);
	return res;
}

// ---------------------------------------------------------------------------
// main.
// ---------------------------------------------------------------------------

static void WriteRow(FILE *out, const char *cmd, int size, int conc,
		     const CellResult &r)
{
	fprintf(out, "cxx,%s,%d,%d,%.1f,%.1f,%.1f,%lld\n", cmd, size, conc,
		r.opsPerSec, r.p50us, r.p99us, r.errors);
	fflush(out);
}

int main(int argc, char **argv)
{
	if (argc != 8) {
		fprintf(stderr,
			"usage: %s <gateway> <routerNetId> <serverPort> "
			"<blobFile> <warmupMs> <measuredMs> <outFile>\n",
			argv[0]);
		return 2;
	}
	const std::string gateway = argv[1];
	const AmsNetId serverNetId = make_AmsNetId(argv[2]);
	const uint16_t serverPort =
		static_cast<uint16_t>(strtol(argv[3], nullptr, 10));
	const std::string blobFile = argv[4];
	const std::chrono::milliseconds warmup(strtol(argv[5], nullptr, 10));
	const std::chrono::milliseconds measured(strtol(argv[6], nullptr, 10));
	const std::string outFile = argv[7];

	// AdsLib logs warnings for benign races (e.g. a push landing right
	// after its DEL during the churn cells); keep stderr clean.
	Logger::logLevel = 3; // errors only

	// Shared immutable state.
	{
		std::ifstream f(blobFile, std::ios::binary);
		if (!f) {
			fprintf(stderr, "benchmark: cannot open %s\n",
				blobFile.c_str());
			return 1;
		}
		g_shared.downloadBlob.assign(std::istreambuf_iterator<char>(f),
					     std::istreambuf_iterator<char>());
	}
	for (int size : kSizes) {
		g_shared.payloads[size] = MakePayload(size);
		const std::string name = BenchNameForSize(size);
		std::vector<uint8_t> p;
		p.reserve(name.size() + 1 + g_shared.payloads[size].size());
		p.insert(p.end(), name.begin(), name.end());
		p.push_back(0);
		p.insert(p.end(), g_shared.payloads[size].begin(),
			 g_shared.payloads[size].end());
		g_shared.writeNamePayloads[size] = std::move(p);
	}

	FILE *out = fopen(outFile.c_str(), "w");
	if (!out) {
		fprintf(stderr, "benchmark: cannot open %s for writing\n",
			outFile.c_str());
		return 1;
	}
	fprintf(out, "client,command,size,concurrency,ops_per_sec,p50_us,"
		     "p99_us,errors\n");

	// The cell sequence mirrors runGoSweep exactly: fixed commands at
	// every concurrency, then the push cell, then the size sweep.
	for (const auto *cmd : kFixedCommands) {
		for (int conc : kConcurrencies) {
			CellResult r = RunCell(cmd, 0, conc, gateway,
					       serverNetId, serverPort, warmup,
					       measured);
			WriteRow(out, cmd, 0, conc, r);
			fprintf(stderr, "cxx %s conc=%d: %.1f ops/s\n", cmd,
				conc, r.opsPerSec);
		}
	}
	for (int conc : kConcurrencies) {
		CellResult r = RunPushCell(conc, gateway, serverNetId,
					   serverPort, warmup, measured);
		WriteRow(out, "notify_push", 0, conc, r);
		fprintf(stderr, "cxx notify_push conc=%d: %.1f pushes/s\n",
			conc, r.opsPerSec);
	}
	for (const auto *cmd : kSizeCommands) {
		for (int size : kSizes) {
			for (int conc : kConcurrencies) {
				CellResult r = RunCell(cmd, size, conc, gateway,
						       serverNetId, serverPort,
						       warmup, measured);
				WriteRow(out, cmd, size, conc, r);
				fprintf(stderr, "cxx %s size=%d conc=%d: "
						"%.1f ops/s\n",
					cmd, size, conc, r.opsPerSec);
			}
		}
	}

	fclose(out);
	return 0;
}