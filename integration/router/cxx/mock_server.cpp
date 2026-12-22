// SPDX-License-Identifier: MIT
//
// mock_server — a minimal AMS **server** for integration-testing the Go
// router against the original C++ AdsLib client.
//
// There is no server implementation in the Beckhoff/ADS repo (AdsLib is
// client-only; the real server side lives in TwinCAT/PLC firmware), so this
// is a purpose-built test double. It speaks the AMS/TCP wire protocol:
//
//   [AmsTcpHeader 6B][AoEHeader 32B][payload]
//
// The Go router dials this server (it is registered as a route for the mock's
// NetId) and forwards client request frames to it. This server answers:
//
//   READ_DEVICE_INFO (0x01)  -> version + 16-byte device name
//   READ             (0x02)  -> stored bytes for (indexGroup,indexOffset), or
//                               a deterministic pattern
//   WRITE            (0x03)  -> store the bytes, ack
//   READ_STATE       (0x04)  -> ADS state + device state
//   WRITE_CONTROL    (0x05)  -> ack
//
// Writes are stored in a (indexGroup,indexOffset) -> bytes map so a test can
// write a value and read it back through the router, exercising the full
// round-trip path.
//
// Usage:
//   mock_server --listen 127.0.0.1:48899 --netid 192.168.100.20.1.1

#include <cstdint>
#include <cerrno>
#include <cstring>
#include <cstdio>
#include <cstdlib>
#include <csignal>
#include <string>
#include <vector>
#include <map>
#include <mutex>
#include <thread>
#include <sstream>

#include <arpa/inet.h>
#include <netinet/in.h>
#include <sys/socket.h>
#include <unistd.h>

namespace {

// ---- AMS constants (mirror ads/cmd.go and AmsHeader.h) -------------------
constexpr uint16_t kStateRequest  = 0x0004;
constexpr uint16_t kStateResponse = 0x0005;
constexpr uint16_t kCmdReadDeviceInfo = 0x01;
constexpr uint16_t kCmdRead            = 0x02;
constexpr uint16_t kCmdWrite           = 0x03;
constexpr uint16_t kCmdReadState       = 0x04;
constexpr uint16_t kCmdWriteControl    = 0x05;

constexpr size_t kTcpHeaderSize = 6;
constexpr size_t kAoEHeaderSize = 32;

// kMaxFrameSize mirrors ads.MaxFrameSize (the Go router's cap): a frame
// claiming more than this is hostile — reject rather than allocate.
constexpr uint32_t kMaxFrameSize = 10 * 1024 * 1024;

// ---- little-endian helpers ----------------------------------------------
void putU16(uint8_t *p, uint16_t v) { p[0] = uint8_t(v); p[1] = uint8_t(v >> 8); }
void putU32(uint8_t *p, uint32_t v)
{
	p[0] = uint8_t(v);
	p[1] = uint8_t(v >> 8);
	p[2] = uint8_t(v >> 16);
	p[3] = uint8_t(v >> 24);
}
uint16_t getU16(const uint8_t *p) { return uint16_t(p[0]) | uint16_t(p[1]) << 8; }
uint32_t getU32(const uint8_t *p)
{
	return uint32_t(p[0]) | uint32_t(p[1]) << 8 | uint32_t(p[2]) << 16 |
	       uint32_t(p[3]) << 24;
}

// ---- exact read/write on a blocking socket ------------------------------
bool readExact(int fd, void *buf, size_t n)
{
	auto *p = static_cast<uint8_t *>(buf);
	while (n > 0) {
		const ssize_t got = recv(fd, p, n, 0);
		if (got <= 0) {
			return false;
		}
		p += got;
		n -= size_t(got);
	}
	return true;
}

bool writeExact(int fd, const void *buf, size_t n)
{
	const auto *p = static_cast<const uint8_t *>(buf);
	while (n > 0) {
		const ssize_t sent = send(fd, p, n, 0);
		if (sent <= 0) {
			return false;
		}
		p += sent;
		n -= size_t(sent);
	}
	return true;
}

// ---- parsed request frame -----------------------------------------------
struct Request {
	uint8_t targetNetId[6];
	uint16_t targetPort;
	uint8_t sourceNetId[6];
	uint16_t sourcePort;
	uint16_t cmdId;
	uint16_t stateFlags;
	uint32_t length;
	uint32_t errorCode;
	uint32_t invokeId;
	std::vector<uint8_t> payload;
};

// ---- the mock server -----------------------------------------------------
class MockServer {
  public:
	MockServer(const std::string &listenAddr, const std::string &netId)
	    : m_NetIdStr(netId)
	{
		parseNetId(netId, m_NetId);
		m_ListenAddr = listenAddr;
	}

	void run()
	{
		const int listenFD = makeListener(m_ListenAddr);
		if (listenFD < 0) {
			return;
		}
		log("listening on " + m_ListenAddr + " as " + m_NetIdStr);
		for (;;) {
			const int fd = accept(listenFD, nullptr, nullptr);
			if (fd < 0) {
				break;
			}
			log("router connected");
			// One goroutine/thread per connection, like the Go router.
			std::thread([this, fd]() { serveConn(fd); }).detach();
		}
		close(listenFD);
	}

  private:
	static int makeListener(const std::string &addr)
	{
		// addr is "host:port"
		const size_t colon = addr.rfind(':');
		if (colon == std::string::npos) {
			log("bad --listen address: " + addr);
			return -1;
		}
		const std::string host = addr.substr(0, colon);
		const int port = atoi(addr.c_str() + colon + 1);

		const int fd = socket(AF_INET, SOCK_STREAM, 0);
		if (fd < 0) {
			log("socket: " + std::string(strerror(errno)));
			return -1;
		}
		const int one = 1;
		setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &one, sizeof(one));

		sockaddr_in addrIn {};
		addrIn.sin_family = AF_INET;
		addrIn.sin_port = htons(uint16_t(port));
		if (host == "0.0.0.0" || host.empty()) {
			addrIn.sin_addr.s_addr = INADDR_ANY;
		} else if (inet_pton(AF_INET, host.c_str(), &addrIn.sin_addr) != 1) {
			log("bad listen host: " + host);
			close(fd);
			return -1;
		}
		if (bind(fd, reinterpret_cast<sockaddr *>(&addrIn), sizeof(addrIn)) < 0) {
			log("bind: " + std::string(strerror(errno)));
			close(fd);
			return -1;
		}
		if (listen(fd, 8) < 0) {
			log("listen: " + std::string(strerror(errno)));
			close(fd);
			return -1;
		}
		// Report the actually-bound port so a harness that asked for
		// port 0 (ephemeral) can learn it. Machine-readable on stdout.
		sockaddr_in bound {};
		socklen_t blen = sizeof(bound);
		if (getsockname(fd, reinterpret_cast<sockaddr *>(&bound),
			       &blen) == 0) {
			printf("MOCK_PORT=%u\n",
			       ntohs(bound.sin_port));
			fflush(stdout);
		}
		return fd;
	}

	void serveConn(int fd)
	{
		for (;;) {
			Request req;
			if (!readFrame(fd, req)) {
				break;
			}
			if (req.stateFlags != kStateRequest) {
				continue; // the router only sends us requests
			}
			std::vector<uint8_t> respPayload;
			handle(req, respPayload);
			if (!sendResponse(fd, req, respPayload)) {
				break;
			}
		}
		close(fd);
		log("router disconnected");
	}

	// Reads one [TcpHeader][AoEHeader][payload] frame. Returns false on EOF.
	bool readFrame(int fd, Request &req)
	{
		uint8_t tcpHdr[kTcpHeaderSize];
		if (!readExact(fd, tcpHdr, kTcpHeaderSize)) {
			return false;
		}
		const uint32_t tcpLen = getU32(tcpHdr + 2);
		if (tcpLen > kMaxFrameSize) {
			// Hostile length: never allocate it, drop the connection.
			log("frame too large, dropping connection");
			return false;
		}
		if (tcpLen < kAoEHeaderSize) {
			// Too short to be AoE: consume the body bytes anyway so
			// the stream stays aligned for the next frame (best-effort
			// resync). Bounded — tcpLen < 32 — so no large allocation.
			std::vector<uint8_t> discard(tcpLen);
			if (!readExact(fd, discard.data(), discard.size())) {
				return false;
			}
			return true;
		}
		std::vector<uint8_t> body(tcpLen);
		if (!readExact(fd, body.data(), tcpLen)) {
			return false;
		}
		const uint8_t *h = body.data();
		memcpy(req.targetNetId, h + 0, 6);
		req.targetPort = getU16(h + 6);
		memcpy(req.sourceNetId, h + 8, 6);
		req.sourcePort = getU16(h + 14);
		req.cmdId = getU16(h + 16);
		req.stateFlags = getU16(h + 18);
		req.length = getU32(h + 20);
		req.errorCode = getU32(h + 24);
		req.invokeId = getU32(h + 28);
		req.payload.assign(h + kAoEHeaderSize, h + tcpLen);
		return true;
	}

	bool sendResponse(int fd, const Request &req,
			 const std::vector<uint8_t> &payload)
	{
		std::vector<uint8_t> frame(kTcpHeaderSize + kAoEHeaderSize +
				       payload.size());
		uint8_t *f = frame.data();
		// TCP header: reserved=0, length = 32 + payload
		putU16(f + 0, 0);
		putU32(f + 2, uint32_t(kAoEHeaderSize + payload.size()));
		// AoE header
		uint8_t *h = f + kTcpHeaderSize;
		// target = the requester (router NetId + client port)
		memcpy(h + 0, req.sourceNetId, 6);
		putU16(h + 6, req.sourcePort);
		// source = this mock server
		memcpy(h + 8, m_NetId, 6);
		putU16(h + 14, req.targetPort);
		putU16(h + 16, req.cmdId);
		putU16(h + 18, kStateResponse);
		putU32(h + 20, uint32_t(payload.size()));
		putU32(h + 24, 0); // errorCode
		putU32(h + 28, req.invokeId);
		if (!payload.empty()) {
			memcpy(h + kAoEHeaderSize, payload.data(), payload.size());
		}
		return writeExact(fd, frame.data(), frame.size());
	}

	void handle(const Request &req, std::vector<uint8_t> &out)
	{
		switch (req.cmdId) {
		case kCmdReadDeviceInfo:
			handleReadDeviceInfo(out);
			break;
		case kCmdRead:
			handleRead(req, out);
			break;
		case kCmdWrite:
			handleWrite(req, out);
			break;
		case kCmdReadState:
			handleReadState(out);
			break;
		case kCmdWriteControl:
			out.assign(4, 0); // result = 0
			break;
		default:
			// Unknown command: succeed with an empty result so the
			// client's ReceiveFrame sees a well-formed (if useless)
			// response rather than hanging.
			out.assign(4, 0);
			break;
		}
	}

	void handleReadDeviceInfo(std::vector<uint8_t> &out)
	{
		// [result u32][version u8][revision u8][build u16][name 16B]
		out.clear();
		putU32Into(out, 0); // result
		out.push_back(1);		 // version
		out.push_back(1);		 // revision
		putU16Into(out, 1000);	 // build
		const std::string name = "MockAMSserver";
		for (size_t i = 0; i < 16; ++i) {
			out.push_back(i < name.size() ? uint8_t(name[i]) : 0);
		}
		log("READ_DEVICE_INFO");
	}

	void handleRead(const Request &req, std::vector<uint8_t> &out)
	{
		if (req.payload.size() < 12) {
			out.assign(8, 0); // result=0, readLength=0
			return;
		}
		const uint32_t group = getU32(req.payload.data() + 0);
		const uint32_t offset = getU32(req.payload.data() + 4);
		uint32_t want = getU32(req.payload.data() + 8);
		// Clamp a hostile length before any resize: the pattern fallback
		// would otherwise allocate up to 4 GiB (bad_alloc).
		if (want > kMaxFrameSize) {
			want = kMaxFrameSize;
		}

		std::vector<uint8_t> data;
		{
			std::lock_guard<std::mutex> lk(m_Mutex);
			auto it = m_Store.find(key(group, offset));
			if (it != m_Store.end()) {
				data = it->second;
			}
		}
		// Fall back to a deterministic pattern when nothing was stored.
		if (data.empty()) {
			data.resize(want);
			for (uint32_t i = 0; i < want; ++i) {
				data[i] = uint8_t(0xA0 + i);
			}
		}
		if (data.size() > want) {
			data.resize(want);
		}

		// Response payload: [result u32][readLength u32][data]
		out.clear();
		putU32Into(out, 0);		 // result
		putU32Into(out, uint32_t(data.size())); // readLength
		out.insert(out.end(), data.begin(), data.end());
		std::ostringstream os;
		os << "READ group=0x" << std::hex << group << " offset=0x"
		   << offset << " len=" << std::dec << data.size();
		log(os.str());
	}

	void handleWrite(const Request &req, std::vector<uint8_t> &out)
	{
		if (req.payload.size() < 12) {
			out.assign(4, 0);
			return;
		}
		const uint32_t group = getU32(req.payload.data() + 0);
		const uint32_t offset = getU32(req.payload.data() + 4);
		const uint32_t len = getU32(req.payload.data() + 8);
		std::vector<uint8_t> data;
		// size() - 12 cannot underflow (payload.size() >= 12 is checked
		// above); the old `size() >= 12 + len` wrapped uint32 for a huge
		// len and then read out of bounds.
		if (len <= req.payload.size() - 12) {
			data.assign(req.payload.data() + 12,
				    req.payload.data() + 12 + len);
		}
		{
			std::lock_guard<std::mutex> lk(m_Mutex);
			m_Store[key(group, offset)] = data;
		}
		out.assign(4, 0); // result = 0
		std::ostringstream os;
		os << "WRITE group=0x" << std::hex << group << " offset=0x"
		   << offset << " len=" << std::dec << data.size();
		log(os.str());
	}

	void handleReadState(std::vector<uint8_t> &out)
	{
		// [result u32][adsState u16][devState u16]
		out.clear();
		putU32Into(out, 0);
		putU16Into(out, 5); // adsState: run
		putU16Into(out, 0); // devState: no error
		log("READ_STATE");
	}

	static void putU32Into(std::vector<uint8_t> &v, uint32_t x)
	{
		v.push_back(uint8_t(x));
		v.push_back(uint8_t(x >> 8));
		v.push_back(uint8_t(x >> 16));
		v.push_back(uint8_t(x >> 24));
	}
	static void putU16Into(std::vector<uint8_t> &v, uint16_t x)
	{
		v.push_back(uint8_t(x));
		v.push_back(uint8_t(x >> 8));
	}

	static std::pair<uint32_t, uint32_t> key(uint32_t g, uint32_t o)
	{
		return { g, o };
	}

	static void parseNetId(const std::string &s, uint8_t out[6])
	{
		// "a.b.c.d.e.f"
		int vals[6] = {0};
		sscanf(s.c_str(), "%d.%d.%d.%d.%d.%d", &vals[0], &vals[1],
		       &vals[2], &vals[3], &vals[4], &vals[5]);
		for (int i = 0; i < 6; ++i) {
			out[i] = uint8_t(vals[i]);
		}
	}

	static void log(const std::string &msg)
	{
		fprintf(stderr, "mock_server: %s\n", msg.c_str());
		fflush(stderr);
	}

	std::string m_ListenAddr;
	std::string m_NetIdStr;
	uint8_t m_NetId[6] {};
	std::mutex m_Mutex;
	std::map<std::pair<uint32_t, uint32_t>, std::vector<uint8_t>> m_Store;
};

} // namespace

int main(int argc, char **argv)
{
	std::string listen = "127.0.0.1:48899";
	std::string netId = "192.168.100.20.1.1";
	for (int i = 1; i < argc; ++i) {
		const std::string a = argv[i];
		if (a == "--listen" && i + 1 < argc) {
			listen = argv[++i];
		} else if (a == "--netid" && i + 1 < argc) {
			netId = argv[++i];
		} else {
			fprintf(stderr,
				"usage: mock_server [--listen host:port] [--netid a.b.c.d.e.f]\n");
			return 2;
		}
	}
	MockServer server(listen, netId);
	server.run();
	return 0;
}
