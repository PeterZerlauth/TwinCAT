// Package integration holds end-to-end tests that drive the Go AMS server
// (server.Register/Serve over an in-memory symbol table) with the original
// C++ AdsLib client from the vendored `third_party/ADS/` clone, through the
// Go router.
//
// **Architecture**: C++ AdsLib client -> Go router (ephemeral loopback) ->
// Go server (port 851, in-memory symbol table). The Go router acts as the
// routing layer: it owns one `AmsRouter` per worker, claims push ports per
// connection, and dispatches frames to the server's handler chain.
//
// **Purpose**: these tests confirm that the Go server correctly serves every
// ADS command the C++ AdsLib client can issue (READ, WRITE, READ_WRITE,
// READ_STATE, WRITE_CONTROL, READ_DEVICE_INFO), and that symbol groups
// 0xF003–0xF00C, notification ADD/DEL, and push throughput all function
// identically on both sides. The C++ client builds custom `AmsRequest` frames
// to replicate AdsLib's internal wire formats byte-for-byte (the public C API
// cannot express the name-tail READs 0xF004/0xF009 — `AdsSyncReadReqEx2`
// conflates AoE size with buffer length).
//
// The tests skip themselves when `integration/server/build/AdsLib/libAdsLib.a`
// is absent, so the Go-only suite stays runnable without a C++ toolchain.
//
// There is no C++ router to use here: AdsLib is client-only (the Windows AMS
// router is closed-source), and the router control plane (0x8001-0x8003) is
// private to the Go port. The C++ client therefore adds a client-side route
// for the router's own NetId and addresses the Go server's registered port
// directly — the router dispatches it locally.
//
// The C++ binaries are produced by cxx/build.sh:
//
//   - server_client: an AdsLib program that exercises READ_DEVICE_INFO,
//     READ_STATE, WRITE_CONTROL, symbol access by name and by handle
//     (0xF003/0xF004/0xF005/0xF006), clamped reads, and error responses.
//   - adstool: Beckhoff's AdsTool CLI (third_party/ADS/AdsTool), an
//     independent external client driven through its real command grammar
//     (state/var/raw/plc) — see cpp_adstool_test.go.
//
// The tests skip themselves when those binaries are absent, so the plain Go
// suite stays runnable without a C++ toolchain. Build them with:
//
//	integration/server/cxx/build.sh
package integration
