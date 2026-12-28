# SPDX-License-Identifier: MIT
#
# run.ps1 - fetch the ADS library and run the plcclient test suite
# against a live PLC (PowerShell / Windows twin of run.sh).
# The router and PLC must already be running. The full report and
# wire trace are written to output.md next to this script (it grows
# while the run is in flight).
#
# Usage:
#   .\run.ps1

$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $here

Write-Host '== go get github.com/PeterZerlauth/TwinCAT@main =='
go get github.com/PeterZerlauth/TwinCAT@main
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host '== go run . > output.md =='
# cmd /c keeps native stderr redirection reliable on Windows PowerShell 5.1.
cmd /c "go run . > output.md 2>&1"
$code = $LASTEXITCODE

Write-Host "== done: $here\output.md (exit $code) =="
exit $code