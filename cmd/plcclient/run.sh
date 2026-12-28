#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# run.sh — build and run the plcclient manual ADS CLI.
#
# plcclient talks to a live TwinCAT router + PLC (client-only; the router
# and PLC must already be running). It builds the Go binary into this
# folder, then invokes it with whatever arguments you pass.
#
# Usage:
#   ./cmd/plcclient/run.sh -netid <ams-netid> <command> [args]
#
# Examples:
#   ./cmd/plcclient/run.sh -netid 192.168.1.10.1.1 state
#   ./cmd/plcclient/run.sh -netid 192.168.1.10.1.1 -symbol MAIN.x read
#   ./cmd/plcclient/run.sh -netid 192.168.1.10.1.1 -symbol MAIN.x write 42
#
# At minimum you need -netid and a command (state, deviceinfo, info, list,
# read, write, watch, notify). Run with no arguments to print full usage.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"   # .../cmd/plcclient
REPO="$(cd "$HERE/../.." && pwd)"                      # repository root
BIN="$HERE/plcclient"                                  # built in-folder, gitignored

cd "$REPO"

echo "== building plcclient =="
go build -o "$BIN" ./cmd/plcclient/

echo "== running plcclient =="
exec "$BIN" "$@"