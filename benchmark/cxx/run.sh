#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# run.sh — rebuild and re-run the AdsLib C++ benchmark client.
#
# bench_client is not standalone: it measures against the shared fixture
# (router + BENCH server) that only the Go driver can start. This script
# builds the client (build.sh), then drives the driver with -cxx-only
# -no-cs: fresh fixture, C++ side only. For the full go + cxx (+ C#)
# sweep use benchmark/run.sh instead.
#
# Usage:
#   ./benchmark/cxx/run.sh            full run (250 ms warmup, 1 s measured)
#   ./benchmark/cxx/run.sh -quick     smoke run (50 ms warmup, 200 ms measured)
#
# Extra flags pass through to the driver. Results default to
# benchmark/results/cxx-only.csv (gitignored; latest.csv stays untouched);
# -out overrides the path.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"   # .../benchmark/cxx
REPO="$(cd "$HERE/../.." && pwd)"                      # repository root
DRIVER="$REPO/benchmark/bench_driver"                  # gitignored

cd "$REPO"

echo "== building C++ client =="
bash benchmark/cxx/build.sh

echo "== building Go driver =="
go build -o "$DRIVER" ./benchmark/

echo "== running the C++ benchmark =="
# The fixed flags come first so user-supplied ones (-quick, -out, …) win.
"$DRIVER" -cxx-only -no-cs -out benchmark/results/cxx-only.csv "$@"