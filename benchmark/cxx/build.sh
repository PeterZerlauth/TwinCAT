#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# build.sh — build the phase-4 benchmark's AdsLib-based client.
#
# Links against the prebuilt AdsLib static library the integration tests
# use (integration/server/build/AdsLib/libAdsLib.a). Build that first with
# integration/server/cxx/build.sh if it is absent (that step needs cmake);
# this script only compiles bench_client.cpp against the headers and the
# prebuilt archive, so it works wherever g++ does.
#
# Usage:  ./benchmark/cxx/build.sh    (idempotent)
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"   # .../benchmark/cxx
REPO="$(cd "$HERE/../.." && pwd)"                      # repository root
ADS_SRC="$REPO/third_party/ADS/AdsLib"                 # include root
ADS_LIB="$REPO/integration/server/build/AdsLib/libAdsLib.a"
OUT="$HERE/bench_client"

if [ ! -f "$ADS_LIB" ]; then
	echo "build.sh: $ADS_LIB not found." >&2
	echo "         Run integration/server/cxx/build.sh first (needs cmake)." >&2
	exit 1
fi

g++ -std=c++14 -O2 -I "$ADS_SRC" \
	"$HERE/bench_client.cpp" "$ADS_LIB" -pthread -o "$OUT"
echo "built $OUT"

# The real-PLC client (roadmap: release tooling) links the same way.
g++ -std=c++14 -O2 -I "$ADS_SRC" \
	"$HERE/plc_bench.cpp" "$ADS_LIB" -pthread -o "$HERE/plc_bench"
echo "built $HERE/plc_bench"