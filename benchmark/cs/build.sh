#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# build.sh — build the C# full-stack benchmark harness (bench_cs).
#
# Needs the .NET 8 SDK (dotnet on PATH). The Beckhoff.TwinCAT.Ads
# NuGet packages are restored on the first build; afterwards the
# build is incremental and works offline.
#
# Usage:  ./benchmark/cs/build.sh    (idempotent)
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"   # .../benchmark/cs

if ! command -v dotnet >/dev/null 2>&1; then
	echo "build.sh: dotnet not found on PATH." >&2
	echo "         Install the .NET 8 SDK to build the C# harness." >&2
	exit 1
fi

dotnet build "$HERE/bench_cs.csproj" -c Release --nologo

echo "built $HERE/bin/Release/net8.0/bench_cs.dll"