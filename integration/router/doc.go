// Package integration holds end-to-end tests that drive the Go AMS router
// with the original C++ AdsLib client from the vendored
// `third_party/ADS/` clone. These tests verify that the Go router correctly
// forwards ADS frames to the C++ side and that the round-trip preserves
// the wire format both clients use.
//
// The C++ side has two binaries, both produced by `cxx/build.sh`:
//
//   - **mock_server**: a minimal AMS responder (AdsLib is client-only;
//     there is no server in the ADS repo). Reached by the Go router over a
//     configured route, it echoes incoming frames so the router's dispatch
//     logic can be validated under realistic ADS traffic.
//
//   - **client**: an AdsLib program that adds a route for the mock's NetId
//     through the Go router and issues ordinary ADS requests (READ, WRITE,
//     STATE, device info, and symbol-table operations). This exercises the
//     full forward-and-return path through the Go router with the original
//     C++ AdsLib client, confirming that the Go router's wire format matches
//     the reference implementation.
//
// Both binaries are built by `integration/router/cxx/build.sh`. The tests
// skip themselves when the binaries are absent, so the plain Go suite
// stays runnable without a C++ toolchain. Build the binaries with:
//
//	integration/router/cxx/build.sh
package integration
