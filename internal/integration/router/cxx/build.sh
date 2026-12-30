#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# build.sh — build the C++ binaries used by the router integration tests:
#
#   1. AdsLib            (static, from the vendored internal/third_party/ADS/
#                         clone, via cmake)
#   2. mock_server       (standalone AMS responder; no AdsLib dependency)
#   3. client            (drives the original C++ AdsLib through the router)
#   4. tls_client        (Secure ADS client; only when AdsLib has TLS support)
#
# Outputs land in integration/router/build/. The Go test harness
# (cpp_client_test.go) skips itself when these binaries are absent, so
# running this script is optional but required to actually exercise the
# C++ client.
#
# Usage:  ./cxx/build.sh      (idempotent; skips the cmake step if AdsLib
#                              is already built)
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"   # .../internal/integration/router/cxx
REPO="$(cd "$HERE/../../../.." && pwd)"                # repository root
ADS_SRC="$REPO/internal/third_party/ADS/AdsLib"  # include root for AdsLib headers
ADS_REPO="$REPO/internal/third_party/ADS"        # cmake source dir
BUILD="$HERE/../build"              # .../internal/integration/router/build (shared with the Go test)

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
		-DWITH_TLS=AUTO \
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

# A TLS-enabled archive drags TlsSocket.cpp into every binary that links
# AdsLib (AmsConnection references it), so all of them need OpenSSL. The
# static lib links OpenSSL privately; consumers add the flags themselves.
TLS_LIBS=""
if ar t "$ADS_LIB" 2>/dev/null | grep -qi tlssocket; then
	TLS_LIBS="-lssl -lcrypto"
fi

# --- 2. mock_server (standalone AMS responder) ---------------------------
echo "== building mock_server =="
$CXX $CXXFLAGS -o "$BUILD/mock_server" "$HERE/mock_server.cpp" -pthread

# --- 3. client (original C++ AdsLib) -------------------------------------
echo "== building client =="
$CXX $CXXFLAGS -I "$ADS_SRC" -o "$BUILD/client" "$HERE/client.cpp" \
	"$ADS_LIB" -pthread $TLS_LIBS

# --- 4. tls_client (Secure ADS client) ------------------------------------
# Only meaningful when the AdsLib archive carries TlsSocket.cpp (WITH_TLS
# found OpenSSL at configure time).
if [ -n "$TLS_LIBS" ]; then
	echo "== building tls_client =="
	$CXX $CXXFLAGS -I "$ADS_SRC" -o "$BUILD/tls_client" "$HERE/tls_client.cpp" \
		"$ADS_LIB" -pthread $TLS_LIBS
else
	echo "== AdsLib built without Secure ADS: skipping tls_client =="
fi

echo
echo "built:"
echo "  $BUILD/mock_server"
echo "  $BUILD/client"
[ -x "$BUILD/tls_client" ] && echo "  $BUILD/tls_client"
echo "run the Go harness with:  go test ./internal/integration/router/ -v"