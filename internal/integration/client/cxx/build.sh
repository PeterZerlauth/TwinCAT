#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# build.sh — build the C++ binary used by the client integration tests:
#
#   mock_server — the standalone AMS test double shared with the router
#                 harness (internal/integration/router/cxx/mock_server.cpp),
#                 compiled into internal/integration/client/build/ so the
#                 client tests can skip themselves independently. The source
#                 is shared, not copied: one mock_server implementation for
#                 the whole repo.
#
# Outputs land in internal/integration/client/build/. The Go test harness
# (cpp_mock_test.go) skips itself when the binary is absent, so running
# this script is optional but required to actually exercise the C++ far end.
#
# Unlike the server/router harnesses this needs no AdsLib and no cmake: the
# mock speaks the AMS/TCP wire protocol directly, so a plain g++ invocation
# suffices.
#
# Usage:  ./cxx/build.sh      (idempotent)
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"     # .../internal/integration/client/cxx
REPO="$(cd "$HERE/../../../.." && pwd)"                  # repository root
MOCK_SRC="$REPO/internal/integration/router/cxx/mock_server.cpp"  # shared source
BUILD="$HERE/../build"                                   # .../internal/integration/client/build

mkdir -p "$BUILD"

CXX="${CXX:-g++}"
CXXFLAGS="${CXXFLAGS:--std=c++14 -O2}"

echo "== building mock_server (from $MOCK_SRC) =="
$CXX $CXXFLAGS -o "$BUILD/mock_server" "$MOCK_SRC" -pthread

echo "built:"
echo "  $BUILD/mock_server"