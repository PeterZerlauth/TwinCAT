// Package realtc is the opt-in conformance suite that
// drives the Go client against a live TwinCAT router.
//
// Run on a Windows machine with TwinCAT running:
//
//	go test -tags realtc ./integration/realtc/
//
// Required env: REALTC_NETID (the PLC's AMS NetId).
// Optional: REALTC_ROUTER (default 127.0.0.1:48898),
// REALTC_PORT (default 851), REALTC_SYMBOL (default
// MAIN.byByte).
//
// Invasive tests are opt-in via env: REALTC_ALLOW_WRITE,
// REALTC_ALLOW_STATE, REALTC_ALLOW_DOWNLOAD,
// REALTC_ALLOW_FILE (+ REALTC_FILE_PATH),
// REALTC_ALLOW_PROC (+ REALTC_NUMPROC,
// REALTC_PROC_CMDLINE), REALTC_RPC (+ REALTC_RPC_METHOD),
// REALTC_STRUCT (+ REALTC_STRUCT_FIELDS), REALTC_ARRAY
// (+ REALTC_ARRAY_DT, REALTC_ARRAY_LEN). Each test's
// skip message names its gate.
package realtc
