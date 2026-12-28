#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# run.sh — fetch the ADS library and run the plcclient test suite
# against a live PLC. The router and PLC must already be running.
# The full report and wire trace are written to output.md next to
# this script (it grows while the run is in flight).
#
# Usage:
#   ./cmd/plcclient/run.sh
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"   # .../cmd/plcclient
cd "$HERE"

echo "== go get github.com/PeterZerlauth/TwinCAT@main =="
go get github.com/PeterZerlauth/TwinCAT@main

echo "== go run . > output.md =="
go run . > output.md 2>&1

echo "== done: $HERE/output.md =="