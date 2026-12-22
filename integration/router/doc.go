// Package integration holds end-to-end tests that drive the Go AMS router
// with the original C++ AdsLib client from the vendored third_party/ADS/ clone.
//
// The C++ side has two binaries, both produced by cxx/build.sh:
//
//   - mock_server: a minimal AMS responder (there is no server in the ADS
//     repo — AdsLib is client-only), reached by the router over a route;
//   - client: an AdsLib program that adds a route for the mock's NetId
//     through the Go router and issues ordinary ADS requests.
//
// The tests skip themselves when those binaries are absent, so the plain Go
// suite stays runnable without a C++ toolchain. Build them with:
//
//	integration/router/cxx/build.sh
package integration
