#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# run.sh — the phase-4 benchmark harness entry point.
#
# Builds the Go driver and (when the AdsLib static library is present) the
# AdsLib-based C++ client, then runs the sweep: one shared router + server,
# both clients walked over the same command sequence, results merged into a
# checked-in CSV. The C# full-stack side (when the .NET SDK is present) runs
# as a self-contained baseline on its own router + server. See
# benchmark/README.md for what is measured and how.
#
# Usage:
#   ./benchmark/run.sh            full run  (250 ms warmup, 1 s measured)
#   ./benchmark/run.sh -quick     smoke run (50 ms warmup, 200 ms measured)
#
# Extra flags are passed through to the driver (e.g. -go-only, -cxx-only,
# -cs-only, -no-cs, -out <path>). The C++ side is skipped automatically with a
# notice when integration/server/build/AdsLib/libAdsLib.a is absent — build it
# first with integration/server/cxx/build.sh (that step needs cmake). The C#
# full-stack side is skipped with a notice when the .NET SDK (dotnet) is absent.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"   # .../benchmark
REPO="$(cd "$HERE/.." && pwd)"                         # repository root
ADS_LIB="$REPO/integration/server/build/AdsLib/libAdsLib.a"
DRIVER="$HERE/bench_driver"                            # built in-folder, gitignored

cd "$REPO"

echo "== building Go driver =="
go build -o "$DRIVER" ./benchmark/

# The driver builds the C++ client on demand, but only when it can link:
# check for the AdsLib archive up front so we can warn instead of fail.
EXTRA=()
if [ ! -f "$ADS_LIB" ]; then
	echo
	echo "note: $ADS_LIB not found."
	echo "      Build it first (needs cmake):  ./integration/server/cxx/build.sh"
	echo "      Running the Go client only for now."
	EXTRA+=(-go-only)
fi

# The C# full-stack harness needs the .NET SDK. The driver skips it
# cleanly when dotnet is absent, but warn up front like the C++ side.
if ! command -v dotnet >/dev/null 2>&1; then
	echo
	echo "note: dotnet not found on PATH."
	echo "      Install the .NET 8 SDK to run the C# full-stack side."
	EXTRA+=(-no-cs)
fi

echo "== running benchmark =="
# shellcheck disable=SC2068  # EXTRA is intentionally word-split into args
"$DRIVER" "${EXTRA[@]}" "$@"

echo
echo "results written; see benchmark/results/ for the checked-in table."