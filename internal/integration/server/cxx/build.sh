#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# build.sh — build the C++ binaries used by the server integration tests:
#
#   1. AdsLib        (static, from the vendored internal/third_party/ADS/
#                     clone, via cmake)
#   2. server_client (drives the original C++ AdsLib against the Go server)
#   3. variable_client (drives the C++ OO high-level APIs: AdsVariable<T>,
#                     AdsNotification, Get/SetTimeout)
#   4. adstool       (Beckhoff's AdsTool CLI, an independent external client)
#
# Outputs land in internal/integration/server/build/. The Go test harnesses
# (cpp_server_test.go, cpp_adstool_test.go) skip themselves when a binary is
# absent, so running this script is optional but required to actually
# exercise the C++ clients.
#
# Usage:  ./cxx/build.sh      (idempotent; skips the cmake step if AdsLib
#                              is already built)
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"   # .../internal/integration/server/cxx
REPO="$(cd "$HERE/../../../.." && pwd)"                # repository root
ADS_SRC="$REPO/internal/third_party/ADS/AdsLib"  # include root for AdsLib headers
ADS_REPO="$REPO/internal/third_party/ADS"        # cmake source dir
BUILD="$HERE/../build"              # .../internal/integration/server/build

mkdir -p "$BUILD"

CXX="${CXX:-g++}"
CXXFLAGS="${CXXFLAGS:--std=c++14 -O2}"

# --- 1. AdsLib (static library) ------------------------------------------
ADS_LIB="$BUILD/AdsLib/libAdsLib.a"
if [ ! -f "$ADS_LIB" ]; then
	echo "== building AdsLib (cmake) =="
	cmake -S "$ADS_REPO" -B "$BUILD" \
		-DCMAKE_BUILD_TYPE=Release \
		-DSTANDALONE_ONLY=ON \
		-DWITH_TLS=OFF \
		-DWITH_TESTS=OFF \
		-DWITH_EXAMPLES=OFF >/dev/null
	# nproc is Linux-only; fall back to sysctl (macOS) then a safe default.
	JOBS="$(nproc 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 2)"
	cmake --build "$BUILD" --target AdsLib -j"$JOBS" >/dev/null
else
	echo "== AdsLib already built: $ADS_LIB =="
fi

if [ ! -f "$ADS_LIB" ]; then
	echo "error: AdsLib build did not produce $ADS_LIB" >&2
	exit 1
fi

# --- 2. server_client (original C++ AdsLib) ------------------------------
echo "== building server_client =="
$CXX $CXXFLAGS -I "$ADS_SRC" -o "$BUILD/server_client" "$HERE/server_client.cpp" \
	"$ADS_LIB" -pthread

# --- 3. variable_client (OO high-level APIs) ------------------------------
# Drives AdsDevice/AdsVariable<T>/AdsNotification (OO) + Get/SetTimeout
# against the Go server; same single-TU pattern as server_client.
echo "== building variable_client =="
$CXX $CXXFLAGS -I "$ADS_SRC" -o "$BUILD/variable_client" "$HERE/variable_client.cpp" \
	"$ADS_LIB" -pthread

# --- 4. adstool (Beckhoff AdsTool CLI) ------------------------------------
# A single translation unit (AdsTool/main.cpp) built directly against the
# prebuilt AdsLib static library — same pattern as server_client, no cmake
# target needed. It is an independent external client: an end-to-end
# wire-level check of the Go server/router with Beckhoff's own tooling.
echo "== building adstool =="
$CXX $CXXFLAGS -I "$ADS_SRC" -o "$BUILD/adstool" \
	"$REPO/internal/third_party/ADS/AdsTool/main.cpp" "$ADS_LIB" -pthread

echo
echo "built:"
echo "  $BUILD/server_client"
echo "  $BUILD/variable_client"
echo "  $BUILD/adstool"
echo "run the Go harness with:  go test -tags cxx ./internal/integration/server/ -v"