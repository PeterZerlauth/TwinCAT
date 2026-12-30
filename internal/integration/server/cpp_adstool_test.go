//go:build cxx

// Wire tests: Go server driven by the AdsTool CLI.
// adstool -> Go router -> Go server (port 851).

package integration

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// adstoolTimeout bounds a single adstool run.
// Anything near it means a hang, not slowness.
const adstoolTimeout = 30 * time.Second

// runAdstool execs adstool and reports its results.
// stdin is always wired: AdsTool reads it to EOF.
func runAdstool(t *testing.T, bin, gwAddr string, stdin []byte, args ...string) (stdout, stderr string, exitCode int, timedOut bool) {
	t.Helper()

	target := routerNetIDStr + ":" + strconv.Itoa(serverPort)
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

// requireAdstoolOK runs adstool, failing the test
// unless it exits 0; returns its stdout.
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

// adstoolExitCode runs adstool and returns its exit
// code, failing on a hang. For negative paths.
func adstoolExitCode(t *testing.T, bin, gwAddr string, stdin []byte, args ...string) int {
	t.Helper()

	_, _, code, timedOut := runAdstool(t, bin, gwAddr, stdin, args...)
	if timedOut {
		t.Fatalf("adstool %v hung (>%s)", args, adstoolTimeout)
	}
	return code
}

// TestAdsToolState checks READ_STATE via adstool: the
// server is RUN after registration; --compare matches.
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

// TestAdsToolVar checks the var command: 0xF003 name
// lookup, 0xF005 typed IO, and server error responses.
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

	// Read-only: write denied (0x0723, non-zero exit).
	if code := adstoolExitCode(t, bin, gw, nil, "var", "--type=WORD", "MAIN.roConst", "5"); code == 0 {
		t.Errorf("write to read-only symbol exited 0, want non-zero")
	}

	// Unknown symbol: 0x0710 SYMBOLNOTFOUND.
	if code := adstoolExitCode(t, bin, gw, nil, "var", "--type=DWORD", "MAIN.nope"); code == 0 {
		t.Errorf("unknown symbol exited 0, want non-zero")
	}
}

// TestAdsToolRaw checks the raw command: pure reads,
// pure writes, and the atomic read-write (0xF005).
func TestAdsToolRaw(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r, "", false)
	gw := r.Address()

	// Pure read: 4 raw bytes, no newline.
	out := requireAdstoolOK(t, bin, gw, nil, "raw", "--read=4", "0xF005", "1")
	if out != string([]byte{42, 0, 0, 0}) {
		t.Errorf("raw read = % x, want 2b 00 00 00", []byte(out))
	}

	// Pure write: stdin is the data, stdout is empty.
	requireAdstoolOK(t, bin, gw, []byte{7, 0, 0, 0}, "raw", "0xF005", "1")
	out = requireAdstoolOK(t, bin, gw, nil, "var", "--type=DWORD", "MAIN.nCounter")
	if got := strings.TrimSpace(out); got != "7" {
		t.Errorf("read-back after raw write = %q, want %q", got, "7")
	}

	// Read-write: write stdin, then print the read.
	out = requireAdstoolOK(t, bin, gw, []byte{9, 0, 0, 0}, "raw", "--read=4", "0xF005", "1")
	if out != string([]byte{9, 0, 0, 0}) {
		t.Errorf("raw read-write output = % x, want 09 00 00 00", []byte(out))
	}
	out = requireAdstoolOK(t, bin, gw, nil, "var", "--type=DWORD", "MAIN.nCounter")
	if got := strings.TrimSpace(out); got != "9" {
		t.Errorf("read-back after raw read-write = %q, want %q", got, "9")
	}
}

// TestAdsToolPlc checks the plc family: show-symbols
// walks the upload blob; read/write-symbol do typed IO.
func TestAdsToolPlc(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r, "", false)
	gw := r.Address()

	// show-symbols prints JSON per entry; hex fields
	// are lowercase.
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

	// BIGTYPE prints raw bytes; warning goes to stderr.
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

	// BIGTYPE write resizes to the symbol's buffer size.
	requireAdstoolOK(t, bin, gw, nil, "plc", "write-symbol", "MAIN.pt", "abcd")
	if out := requireAdstoolOK(t, bin, gw, nil, "plc", "read-symbol", "MAIN.pt"); out != "abcd" {
		t.Errorf("read-back after BIGTYPE write = %q, want %q", out, "abcd")
	}

	// Unknown symbol: 0x0710 SYMBOLNOTFOUND.
	if code := adstoolExitCode(t, bin, gw, nil, "plc", "read-symbol", "MAIN.nope"); code == 0 {
		t.Errorf("unknown symbol exited 0, want non-zero")
	}
}

// TestAdsToolSysServ checks `sysserv`: reconfig drives
// the Reconfig contract, leaving the server in CONFIG.
func TestAdsToolSysServ(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r, "", false)
	gw := r.Address()

	// Reconfig restarts the server into CONFIG, exit 0.
	requireAdstoolOK(t, bin, gw, nil, "sysserv", "reconfig")

	// After the reconfig the device sits in CONFIG (15).
	out := requireAdstoolOK(t, bin, gw, nil, "state")
	if got := strings.TrimSpace(out); got != "15" {
		t.Errorf("state after reconfig = %q, want %q (CONFIG)", got, "15")
	}
}

// TestAdsToolFile checks the file service: write/read,
// append, ENSURE_DIR, find, rename, delete.
func TestAdsToolFile(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	root := t.TempDir()
	startGoServer(t, r, root, false)
	gw := r.Address()

	hostPath := func(rel string) string { return filepath.Join(root, rel) }
	hostContent := func(t *testing.T, rel string) string {
		t.Helper()
		b, err := os.ReadFile(hostPath(rel))
		if err != nil {
			t.Fatalf("host file %s: %v", rel, err)
		}
		return string(b)
	}

	// Write: stdin becomes the content; open truncates.
	requireAdstoolOK(t, bin, gw, []byte("hello from adstool"),
		"file", "write", "/greeting.txt")
	if got := hostContent(t, "greeting.txt"); got != "hello from adstool" {
		t.Errorf("host file after write = %q, want %q", got, "hello from adstool")
	}

	// Read: FREAD returns the file; EOF ends the loop.
	out := requireAdstoolOK(t, bin, gw, nil, "file", "read", "/greeting.txt")
	if got := strings.TrimSpace(out); got != "hello from adstool" {
		t.Errorf("file read = %q, want %q", got, "hello from adstool")
	}

	// Append: --append switches FOPEN to APPEND mode.
	requireAdstoolOK(t, bin, gw, []byte(" more"), "file", "write", "--append", "/greeting.txt")
	if got := hostContent(t, "greeting.txt"); got != "hello from adstool more" {
		t.Errorf("host file after append = %q, want %q", got, "hello from adstool more")
	}

	// ENSURE_DIR: a write creates missing directories.
	requireAdstoolOK(t, bin, gw, []byte("nested"), "file", "write", "/sub/nested.txt")
	if got := hostContent(t, filepath.Join("sub", "nested.txt")); got != "nested" {
		t.Errorf("host file after ENSURE_DIR write = %q, want %q", got, "nested")
	}

	// Find walks the whole jail; both files show up.
	out = requireAdstoolOK(t, bin, gw, nil, "file", "find", "/")
	if !strings.Contains(out, "greeting.txt") || !strings.Contains(out, "nested.txt") {
		t.Errorf("file find / output missing entries:\n%s", out)
	}

	// Find on a missing path: exit non-zero (1804).
	if code := adstoolExitCode(t, bin, gw, nil, "file", "find", "/nope"); code == 0 {
		t.Errorf("file find /nope exited 0, want non-zero (1804)")
	}

	// Read a missing file: FOPEN fails (1804).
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

	// Rename needs --overwrite onto an existing dest.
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

	// Delete removes the file; second delete fails.
	requireAdstoolOK(t, bin, gw, nil, "file", "delete", "/other.txt")
	if _, err := os.Lstat(hostPath("other.txt")); !os.IsNotExist(err) {
		t.Errorf("other.txt still exists after delete: %v", err)
	}
	if code := adstoolExitCode(t, bin, gw, nil, "file", "delete", "/other.txt"); code == 0 {
		t.Errorf("delete of missing file exited 0, want non-zero (1804)")
	}
}

// TestAdsToolStartProcess checks the process-spawning
// service: detached spawn, and refusal without it.
func TestAdsToolStartProcess(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	dir := t.TempDir()
	startGoServer(t, r, "", true)
	gw := r.Address()

	// Spawn a child; the touched file proves the cwd.
	requireAdstoolOK(t, bin, gw, nil,
		"startprocess", "--directory="+dir, "/bin/sh", `-c "touch spawned"`)
	waitForSpawned(t, filepath.Join(dir, "spawned"))

	// --hidden rides the options word (bit 16).
	requireAdstoolOK(t, bin, gw, nil,
		"startprocess", "--hidden", "--directory="+dir,
		"/bin/sh", `-c "touch hidden-spawned"`)
	waitForSpawned(t, filepath.Join(dir, "hidden-spawned"))

	// No service: ErrServiceNotSupported.
	r2 := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r2, "", false)
	if code := adstoolExitCode(t, bin, r2.Address(), nil,
		"startprocess", "/bin/true"); code == 0 {
		t.Errorf("startprocess on a proc-less server exited 0, want non-zero (ErrServiceNotSupported)")
	}
}

// TestAdsToolTwinCATOnlyServicesNegative: TwinCAT-only services
// (registry, license, rtime, ecat, dc-diag) ride index groups the
// Go server does not serve. Each must fail cleanly with a non-zero
// exit and an ErrInvalidGroup report on stderr — never hang.
func TestAdsToolTwinCATOnlyServicesNegative(t *testing.T) {
	bin := requireBin(t, "adstool")
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	startGoServer(t, r, "", false)
	gw := r.Address()

	// ErrInvalidGroup 0x0702 is the server's answer to every
	// TwinCAT-only index group. AdsException messages carry it
	// decimal (1794), service log lines hex (0x702).
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"registry export", []string{"registry", "export",
			`HKEY_LOCAL_MACHINE\Software\Beckhoff\TwinCAT3`}},
		{"license onlineinfo", []string{"license", "onlineinfo"}},
		{"license platformid", []string{"license", "platformid"}},
		{"license systemid", []string{"license", "systemid"}},
		{"license volumeno", []string{"license", "volumeno"}},
		{"rtime read-latency", []string{"rtime", "read-latency"}},
		{"ecat list-masters", []string{"ecat", "list-masters"}},
		{"ecat list-slaves", []string{"ecat", "list-slaves"}},
		{"dc-diag print", []string{"dc-diag", "print"}},
		{"dc-diag activate", []string{"dc-diag", "activate"}},
		{"dc-diag deactivate", []string{"dc-diag", "deactivate"}},
		{"dc-diag clear", []string{"dc-diag", "clear"}},
	} {
		out, se, code, timedOut := runAdstool(t, bin, gw, nil, tc.args...)
		if timedOut {
			t.Errorf("%s hung (> %s)", tc.name, adstoolTimeout)
			continue
		}
		if code == 0 {
			t.Errorf("%s exited 0, want non-zero\nstdout: %s\nstderr: %s",
				tc.name, out, se)
			continue
		}
		if !strings.Contains(se, "1794") && !strings.Contains(se, "0x702") {
			t.Errorf("%s: no ErrInvalidGroup (0x0702/1794) in output\n"+
				"stdout: %s\nstderr: %s", tc.name, out, se)
		}
	}

	// pciscan: the Go server answers ErrInvalidGroup too, but
	// adstool maps PciScan's bool result onto the exit code, so
	// a failed scan exits 0 — assert on the stderr report only.
	out, se, _, timedOut := runAdstool(t, bin, gw, nil, "pciscan", "4660")
	if timedOut {
		t.Errorf("pciscan hung (> %s)", adstoolTimeout)
	} else if !strings.Contains(se, "0x702") {
		t.Errorf("pciscan: no ErrInvalidGroup (0x702) in output\n"+
			"stdout: %s\nstderr: %s", out, se)
	}
}

// waitForSpawned polls for path, failing after 5s.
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
