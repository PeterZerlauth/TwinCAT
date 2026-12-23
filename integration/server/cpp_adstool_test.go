//go:build cxx

// End-to-end wire-level tests that drive the Go AMS server and router with
// Beckhoff's own AdsTool CLI (third_party/ADS/AdsTool, built by
// cxx/build.sh), an independent external client:
//
//	adstool -> Go router (:ephemeral) -> Go server (port 851)
//
// Unlike the hand-written server_client harness, adstool speaks its real
// command grammar, so these tests verify the wire formats the way an
// outside tooling sees them: the symbol upload (0xF00C/0xF00B) via
// `plc show-symbols`, the name→handle lookup (0xF003) plus handle IO
// (0xF005) via `var` and `plc read-symbol`/`write-symbol`, raw index-group
// IO via `raw`, and READ_STATE via `state`.
//
// Invocation (AdsTool pops the target first, then the global options):
//
//	adstool <routerNetID>:<port> --gw=<router TCP addr> <command> ...
//
// Two caveats baked into the assertions below:
//
//   - The OS masks exit statuses to 8 bits, so an ADS error like 0x0723
//     (1827) surfaces as 35. Failure paths therefore assert "non-zero",
//     not the exact code; the exact code is visible in adstool's logged
//     stderr.
//   - AdsTool's `netid` command queries an AMS router over UDP (port
//     48898), which the Go router does not serve (TCP-only). That command
//     is therefore not testable here — a router-side gap, not a server
//     parity one.
//
// Gated behind the "cxx" build tag like the server_client harness. Build
// with integration/server/cxx/build.sh, then run:
//
//	go test -tags cxx ./integration/server/ -v

package integration

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// adstoolTimeout bounds a single adstool run. AdsLib's connect timeout
// defaults to 20 s; everything here is loopback, so anything approaching
// the bound is a hang, not slowness.
const adstoolTimeout = 30 * time.Second

// runAdstool execs adstool against the router at gwAddr, with the given
// stdin payload and command arguments (the target and --gw are prepended).
// It returns stdout, stderr, the exit code, and whether the timeout fired.
//
// stdin is always wired to a reader (empty when nil): AdsTool reads stdin
// to EOF whenever it is not a terminal, which is the case under a test
// harness, so a nil stdin would otherwise block on an inherited pipe.
func runAdstool(t *testing.T, bin, gwAddr string, stdin []byte, args ...string) (stdout, stderr string, exitCode int, timedOut bool) {
	t.Helper()

	target := routerNetIDStr + ":" + fmt.Sprint(serverPort)
	fullArgs := append([]string{target, "--gw=" + gwAddr}, args...)

	ctx, cancel := context.WithTimeout(context.Background(), adstoolTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, fullArgs...)
	cmd.Stdin = bytes.NewReader(stdin)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	runErr := cmd.Run()

	t.Logf("adstool %s (stdin %d bytes)", strings.Join(fullArgs, " "), len(stdin))
	if out := outBuf.String(); out != "" {
		t.Logf("adstool stdout: %q", out)
	}
	if se := errBuf.String(); se != "" {
		t.Logf("adstool stderr: %s", se)
	}

	if ctx.Err() != nil {
		return outBuf.String(), errBuf.String(), 0, true
	}
	if runErr != nil {
		var ee *exec.ExitError
		if !errors.As(runErr, &ee) {
			t.Fatalf("adstool run: %v", runErr)
		}
		return outBuf.String(), errBuf.String(), ee.ExitCode(), false
	}
	return outBuf.String(), errBuf.String(), 0, false
}

// requireAdstoolOK runs adstool and fails the test unless it exits 0,
// returning its stdout.
func requireAdstoolOK(t *testing.T, bin, gwAddr string, stdin []byte, args ...string) string {
	t.Helper()

	out, se, code, timedOut := runAdstool(t, bin, gwAddr, stdin, args...)
	if timedOut {
		t.Fatalf("adstool %v hung (>%s)\nstderr:\n%s", args, adstoolTimeout, se)
	}
	if code != 0 {
		t.Fatalf("adstool %v exited %d, want 0\nstderr:\n%s", args, code, se)
	}
	return out
}

// adstoolExitCode runs adstool and returns its exit code, failing the test
// on a hang. Used for the negative paths, where a non-zero code is the
// expected outcome.
func adstoolExitCode(t *testing.T, bin, gwAddr string, stdin []byte, args ...string) int {
	t.Helper()

	_, _, code, timedOut := runAdstool(t, bin, gwAddr, stdin, args...)
	if timedOut {
		t.Fatalf("adstool %v hung (>%s)", args, adstoolTimeout)
	}
	return code
}

// TestAdsToolState checks READ_STATE through adstool: the server starts in
// CONFIG and a successful router registration flips it to RUN (5), which
// `state` must report, and `state --compare` must accept/reject accordingly.
func TestAdsToolState(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r, "", false)
	gw := r.Address()

	out := requireAdstoolOK(t, bin, gw, nil, "state")
	if got := strings.TrimSpace(out); got != "5" {
		t.Errorf("state = %q, want %q (RUN after registration)", got, "5")
	}
	if code := adstoolExitCode(t, bin, gw, nil, "state", "--compare", "5"); code != 0 {
		t.Errorf("state --compare 5 exit = %d, want 0", code)
	}
	if code := adstoolExitCode(t, bin, gw, nil, "state", "--compare", "6"); code != 1 {
		t.Errorf("state --compare 6 exit = %d, want 1 (STOP is not the current state)", code)
	}
}

// TestAdsToolVar checks the `var` command's typed IO: 0xF003 name→handle
// lookup, 0xF005 reads with decimal printing for the 1/2/4/8-byte sizes,
// typed writes, and the server's error responses (read-only write, unknown
// symbol).
func TestAdsToolVar(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r, "", false)
	gw := r.Address()

	for _, tc := range []struct{ typ, sym, want string }{
		{"DWORD", "MAIN.nCounter", "42"},
		{"BOOL", "MAIN.byFlag", "1"},
		{"WORD", "MAIN.roConst", "258"}, // 0x0102 little-endian
	} {
		out := requireAdstoolOK(t, bin, gw, nil, "var", "--type="+tc.typ, tc.sym)
		if got := strings.TrimSpace(out); got != tc.want {
			t.Errorf("var --type=%s %s = %q, want %q", tc.typ, tc.sym, got, tc.want)
		}
	}

	// Typed write, then read the new value back.
	requireAdstoolOK(t, bin, gw, nil, "var", "--type=DWORD", "MAIN.nCounter", "1234")
	out := requireAdstoolOK(t, bin, gw, nil, "var", "--type=DWORD", "MAIN.nCounter")
	if got := strings.TrimSpace(out); got != "1234" {
		t.Errorf("read-back after write = %q, want %q", got, "1234")
	}

	// Read-only symbol: the write must be denied (0x0723 ACCESS_DENIED,
	// masked to a non-zero exit status).
	if code := adstoolExitCode(t, bin, gw, nil, "var", "--type=WORD", "MAIN.roConst", "5"); code == 0 {
		t.Errorf("write to read-only symbol exited 0, want non-zero")
	}

	// Unknown symbol: 0x0710 SYMBOLNOTFOUND.
	if code := adstoolExitCode(t, bin, gw, nil, "var", "--type=DWORD", "MAIN.nope"); code == 0 {
		t.Errorf("unknown symbol exited 0, want non-zero")
	}
}

// TestAdsToolRaw checks the `raw` command against the server's raw
// index-group IO: a pure read (--read=N, empty stdin) prints the raw bytes,
// a pure write (stdin payload, no --read) prints nothing, and both together
// exercise the atomic read-write (0xF005 write-then-read).
func TestAdsToolRaw(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r, "", false)
	gw := r.Address()

	// Pure read of handle 1 (MAIN.nCounter): 4 raw bytes, no newline.
	out := requireAdstoolOK(t, bin, gw, nil, "raw", "--read=4", "0xF005", "1")
	if out != string([]byte{42, 0, 0, 0}) {
		t.Errorf("raw read = % x, want 2b 00 00 00", []byte(out))
	}

	// Pure write: the stdin payload is the write data, stdout stays empty;
	// the value must be visible afterwards.
	requireAdstoolOK(t, bin, gw, []byte{7, 0, 0, 0}, "raw", "0xF005", "1")
	out = requireAdstoolOK(t, bin, gw, nil, "var", "--type=DWORD", "MAIN.nCounter")
	if got := strings.TrimSpace(out); got != "7" {
		t.Errorf("read-back after raw write = %q, want %q", got, "7")
	}

	// Read-write: write the stdin payload, then print the post-write read.
	out = requireAdstoolOK(t, bin, gw, []byte{9, 0, 0, 0}, "raw", "--read=4", "0xF005", "1")
	if out != string([]byte{9, 0, 0, 0}) {
		t.Errorf("raw read-write output = % x, want 09 00 00 00", []byte(out))
	}
	out = requireAdstoolOK(t, bin, gw, nil, "var", "--type=DWORD", "MAIN.nCounter")
	if got := strings.TrimSpace(out); got != "9" {
		t.Errorf("read-back after raw read-write = %q, want %q", got, "9")
	}
}

// TestAdsToolPlc checks the `plc` command family over the symbol upload:
// show-symbols walks the 0xF00C/0xF00B blob, read-symbol/write-symbol do
// typed IO (decimal printing per dataType, raw bytes for BIGTYPE) with the
// whole-buffer write for composite types, and unknown symbols are rejected.
func TestAdsToolPlc(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r, "", false)
	gw := r.Address()

	// show-symbols prints one JSON object per entry; the hex fields are
	// lowercase. The dataType assertion keeps its trailing comma so it
	// matches DINT (0x3) exactly and not any 0x3x code.
	out := requireAdstoolOK(t, bin, gw, nil, "plc", "show-symbols")
	for _, want := range []string{
		`"name": "MAIN.nCounter"`,
		`"name": "MAIN.byFlag"`,
		`"name": "MAIN.roConst"`,
		`"name": "MAIN.pt"`,
		`"typeName": "DINT"`,
		`"typeName": "BIGTYPE"`,
		`"iGroup": "0xf005"`,
		`"dataType": "0x3",`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("show-symbols output missing %s", want)
		}
	}

	// Typed reads print decimal per the symbol's dataType.
	for _, tc := range []struct{ sym, want string }{
		{"MAIN.nCounter", "42"},
		{"MAIN.byFlag", "1"},
		{"MAIN.roConst", "258"},
	} {
		out := requireAdstoolOK(t, bin, gw, nil, "plc", "read-symbol", tc.sym)
		if got := strings.TrimSpace(out); got != tc.want {
			t.Errorf("read-symbol %s = %q, want %q", tc.sym, got, tc.want)
		}
	}

	// BIGTYPE has no decimal printing: the raw bytes go to stdout (the
	// "unsupported dataType" warning goes to stderr).
	out = requireAdstoolOK(t, bin, gw, nil, "plc", "read-symbol", "MAIN.pt")
	if out != string([]byte{1, 2, 3, 4}) {
		t.Errorf("read-symbol MAIN.pt = % x, want 01 02 03 04", []byte(out))
	}

	// Fixed-type write, then read the new value back.
	requireAdstoolOK(t, bin, gw, nil, "plc", "write-symbol", "MAIN.nCounter", "99")
	out = requireAdstoolOK(t, bin, gw, nil, "plc", "read-symbol", "MAIN.nCounter")
	if got := strings.TrimSpace(out); got != "99" {
		t.Errorf("read-back after write-symbol = %q, want %q", got, "99")
	}

	// BIGTYPE write: the default branch resizes the value to the symbol's
	// whole-buffer size (4 bytes here) and writes it.
	requireAdstoolOK(t, bin, gw, nil, "plc", "write-symbol", "MAIN.pt", "abcd")
	if out := requireAdstoolOK(t, bin, gw, nil, "plc", "read-symbol", "MAIN.pt"); out != "abcd" {
		t.Errorf("read-back after BIGTYPE write = %q, want %q", out, "abcd")
	}

	// Unknown symbol: 0x0710 SYMBOLNOTFOUND.
	if code := adstoolExitCode(t, bin, gw, nil, "plc", "read-symbol", "MAIN.nope"); code == 0 {
		t.Errorf("unknown symbol exited 0, want non-zero")
	}
}

// TestAdsToolSysServ checks the `sysserv` command: reconfig drives the
// SysServAccess::Reconfig contract against the Go server — read the
// SYSTEMSERVICE_SYSSERV_STATE group (240), WRITE_CONTROL(ADSSTATE_RECONFIG),
// then poll until the restart counter changes and the device is back in
// CONFIG. A successful reconfig exits 0 and leaves the server in CONFIG (15).
func TestAdsToolSysServ(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r, "", false)
	gw := r.Address()

	// The server starts registered (RUN); reconfig must restart it into
	// CONFIG and exit 0 (SysServAccess::Reconfig's success path).
	requireAdstoolOK(t, bin, gw, nil, "sysserv", "reconfig")

	// After the reconfig the device sits in CONFIG (15).
	out := requireAdstoolOK(t, bin, gw, nil, "state")
	if got := strings.TrimSpace(out); got != "15" {
		t.Errorf("state after reconfig = %q, want %q (CONFIG)", got, "15")
	}
}

// TestAdsToolFile checks the `file` command family against the server's
// file service (SYSTEMSERVICE_F* groups): the write/read round trip
// (FOPEN/FWRITE/FCLOSE and FOPEN/FREAD with the EOF-is-success contract),
// --append, ENSURE_DIR's parent creation, find's directory walk, rename's
// OVERWRITE gate, and delete — each verified both through adstool's exit
// status and on the host side of the jail root.
func TestAdsToolFile(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	root := t.TempDir()
	startGoServer(t, r, root, false)
	gw := r.Address()

	hostPath := func(rel string) string { return filepath.Join(root, rel) }
	hostContent := func(t2 *testing.T, rel string) string {
		t2.Helper()
		b, err := os.ReadFile(hostPath(rel))
		if err != nil {
			t2.Fatalf("host file %s: %v", rel, err)
		}
		return string(b)
	}

	// Write: stdin becomes the file's content (WRITE|BINARY|PLUS|
	// ENSURE_DIR — no OVERWRITE, so the open must truncate unconditionally).
	requireAdstoolOK(t, bin, gw, []byte("hello from adstool"),
		"file", "write", "/greeting.txt")
	if got := hostContent(t, "greeting.txt"); got != "hello from adstool" {
		t.Errorf("host file after write = %q, want %q", got, "hello from adstool")
	}

	// Read: the whole file comes back over FREAD; the 1MB loop ends when
	// the server answers EOF with zero bytes (exit 0, not 1804).
	out := requireAdstoolOK(t, bin, gw, nil, "file", "read", "/greeting.txt")
	if got := strings.TrimSpace(out); got != "hello from adstool" {
		t.Errorf("file read = %q, want %q", got, "hello from adstool")
	}

	// Append: --append switches FOPEN to APPEND mode.
	requireAdstoolOK(t, bin, gw, []byte(" more"), "file", "write", "--append", "/greeting.txt")
	if got := hostContent(t, "greeting.txt"); got != "hello from adstool more" {
		t.Errorf("host file after append = %q, want %q", got, "hello from adstool more")
	}

	// ENSURE_DIR: a write into a missing directory creates it.
	requireAdstoolOK(t, bin, gw, []byte("nested"), "file", "write", "/sub/nested.txt")
	if got := hostContent(t, filepath.Join("sub", "nested.txt")); got != "nested" {
		t.Errorf("host file after ENSURE_DIR write = %q, want %q", got, "nested")
	}

	// Find: the walk covers the whole jail (default maxdepth) — both the
	// top-level file and the nested one show up.
	out = requireAdstoolOK(t, bin, gw, nil, "file", "find", "/")
	if !strings.Contains(out, "greeting.txt") || !strings.Contains(out, "nested.txt") {
		t.Errorf("file find / output missing entries:\n%s", out)
	}

	// Find a missing base path: AdsFile::Find returns 1804 (non-zero exit).
	if code := adstoolExitCode(t, bin, gw, nil, "file", "find", "/nope"); code == 0 {
		t.Errorf("file find /nope exited 0, want non-zero (1804)")
	}

	// Read a missing file: FOPEN fails with 1804 (non-zero exit).
	if code := adstoolExitCode(t, bin, gw, nil, "file", "read", "/nope.txt"); code == 0 {
		t.Errorf("file read /nope.txt exited 0, want non-zero (1804)")
	}

	// Rename: the source moves to the destination.
	requireAdstoolOK(t, bin, gw, nil, "file", "rename", "/greeting.txt", "/renamed.txt")
	if _, err := os.Lstat(hostPath("greeting.txt")); !os.IsNotExist(err) {
		t.Errorf("greeting.txt still exists after rename: %v", err)
	}
	if got := hostContent(t, "renamed.txt"); got != "hello from adstool more" {
		t.Errorf("renamed.txt content = %q, want the moved content", got)
	}

	// Rename onto an existing destination without --overwrite fails
	// (ErrDeviceExists); with --overwrite it replaces.
	requireAdstoolOK(t, bin, gw, []byte("other"), "file", "write", "/other.txt")
	if code := adstoolExitCode(t, bin, gw, nil,
		"file", "rename", "/renamed.txt", "/other.txt"); code == 0 {
		t.Errorf("rename onto existing exited 0, want non-zero (ErrDeviceExists)")
	}
	requireAdstoolOK(t, bin, gw, nil,
		"file", "rename", "--overwrite", "/renamed.txt", "/other.txt")
	if got := hostContent(t, "other.txt"); got != "hello from adstool more" {
		t.Errorf("other.txt after --overwrite rename = %q, want the renamed content", got)
	}

	// Delete: the file goes away; a second delete fails (1804).
	requireAdstoolOK(t, bin, gw, nil, "file", "delete", "/other.txt")
	if _, err := os.Lstat(hostPath("other.txt")); !os.IsNotExist(err) {
		t.Errorf("other.txt still exists after delete: %v", err)
	}
	if code := adstoolExitCode(t, bin, gw, nil, "file", "delete", "/other.txt"); code == 0 {
		t.Errorf("delete of missing file exited 0, want non-zero (1804)")
	}
}

// TestAdsToolStartProcess checks the startprocess command against the
// server's process-spawning service (SYSTEMSERVICE_STARTPROCESS, group
// 500 over CmdWrite): adstool sends the AdsStartProcessHeader image and
// the server spawns a detached child; a server without the service
// answers ErrServiceNotSupported (non-zero exit).
func TestAdsToolStartProcess(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	dir := t.TempDir()
	startGoServer(t, r, "", true)
	gw := r.Address()

	// Spawn a detached child with a working directory: adstool exits 0
	// once the server started the process; the child's side effect (the
	// touched file) proves it ran with the requested cwd.
	requireAdstoolOK(t, bin, gw, nil,
		"startprocess", "--directory="+dir, "/bin/sh", `-c "touch spawned"`)
	waitForSpawned(t, filepath.Join(dir, "spawned"))

	// --hidden rides the options word (bit 16); the server accepts it.
	// (The directory is given so the child's cwd is known — without one
	// it inherits the server's working directory.)
	requireAdstoolOK(t, bin, gw, nil,
		"startprocess", "--hidden", "--directory="+dir,
		"/bin/sh", `-c "touch hidden-spawned"`)
	waitForSpawned(t, filepath.Join(dir, "hidden-spawned"))

	// A server without the service answers ErrServiceNotSupported.
	r2 := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r2, "", false)
	if code := adstoolExitCode(t, bin, r2.Address(), nil,
		"startprocess", "/bin/true"); code == 0 {
		t.Errorf("startprocess on a proc-less server exited 0, want non-zero (ErrServiceNotSupported)")
	}
}

// waitForSpawned polls for path to appear, failing the test after 5s.
func waitForSpawned(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never appeared (spawned child never ran?)", path)
}
