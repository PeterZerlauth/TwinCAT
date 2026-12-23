//go:build cxx

// End-to-end tests that drive the Go AMS server with the original C++
// AdsLib client, through the Go router:
//
//	client (C++ AdsLib) -> Go router (:ephemeral) -> Go server (port 851)
//
// These tests are gated behind the "cxx" build tag: the default `go test
// ./...` excludes them entirely (no skips, no test-report noise), because the
// plain Go jobs cannot build the AdsLib harness anyway. Build it first with:
//
//	integration/server/cxx/build.sh
//
// Then run:
//
//	go test -tags cxx ./integration/server/ -v

package integration

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
)

const (
	// routerNetIDStr is the Go router's identity. The C++ client routes it
	// (AdsAddRoute is client-side only) and addresses the Go server's
	// registered port under it, so the router dispatches locally.
	routerNetIDStr = "192.168.100.10.1.1"

	// serverPort is the config-declared AMS port the Go server registers
	// with the router (roadmap S5: static, outside the client pool
	// 30000-30127 that the router allocates per conn).
	serverPort = 851

	// serverName is the device name the Go server reports via
	// READ_DEVICE_INFO; the C++ client checks it.
	serverName = "GOADSSERVER"
)

// buildDir is the directory holding the C++ test binaries (see cxx/build.sh).
func buildDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot determine test file location")
	}
	return filepath.Join(filepath.Dir(thisFile), "build")
}

// requireBin returns the path to a C++ binary, skipping the test when it has
// not been built yet.
func requireBin(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(buildDir(t), name)
	if _, err := os.Stat(p); err != nil {
		t.Skipf("%s not built; run integration/server/cxx/build.sh first (%v)", name, err)
	}
	return p
}

// startRouter runs a Go router in-process on an ephemeral 127.0.0.1 port.
// Start binds synchronously, so the address is ready when it returns.
func startRouter(t *testing.T, netID ads.NetId) *router.Router {
	t.Helper()

	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })
	return r
}

// startGoServer creates a Go server with the symbol layout the C++ client
// expects, registers it with the router on serverPort, and starts serving.
//
// The layout mirrors server testServer (server/handler_test.go) — handle
// 1 MAIN.nCounter (DINT, writable, 42), handle 2 MAIN.byFlag (BOOL,
// writable, true), handle 3 MAIN.roConst (WORD, read-only, 0x0102 LE),
// handle 4 MAIN.pt (BIGTYPE, writable, {1,2,3,4}) — because handles are
// insertion-order and the client's checks assume them. Keep the two in
// sync.
//
// fileDir roots the file service (the SYSTEMSERVICE_F* groups): client
// paths resolve inside it. An empty fileDir leaves the file groups
// answering ErrServiceNotSupported. procs opts the process-spawning
// service (SYSTEMSERVICE_STARTPROCESS) in; off by default like the file
// service.
//
// The conn lifecycle belongs to the test (Register/Serve are the exported
// building blocks): registration completes synchronously before the client
// runs, and the conn is closed via t.Cleanup, which ends Serve. The
// deadline bounds a wedged server conn so it cannot outlive the test.
func startGoServer(t *testing.T, r *router.Router, fileDir string, procs bool) *server.Server {
	t.Helper()

	s := server.NewServer(serverName, serverPort)
	if fileDir != "" {
		if err := s.SetFileRoot(fileDir); err != nil {
			t.Fatalf("SetFileRoot: %v", err)
		}
	}
	if procs {
		s.SetProcessSpawning(true)
	}
	if err := s.AddSymbol("MAIN.nCounter", ads.DTDInt, []byte{42, 0, 0, 0}); err != nil {
		t.Fatalf("AddSymbol MAIN.nCounter: %v", err)
	}
	if err := s.AddSymbol("MAIN.byFlag", ads.DTBool, []byte{1}); err != nil {
		t.Fatalf("AddSymbol MAIN.byFlag: %v", err)
	}
	if err := s.AddReadOnlySymbol("MAIN.roConst", ads.DTWord, []byte{0x02, 0x01}); err != nil {
		t.Fatalf("AddReadOnlySymbol MAIN.roConst: %v", err)
	}
	// BIGTYPE (struct/array/user-defined): a raw little-endian memory
	// image; the C++ checks read/write it as opaque bytes (handle 4).
	if err := s.AddSymbol("MAIN.pt", ads.DTBigType, []byte{1, 2, 3, 4}); err != nil {
		t.Fatalf("AddSymbol MAIN.pt: %v", err)
	}

	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	t.Cleanup(func() { conn.Close() })

	// Register must finish before Serve starts: both read the same conn,
	// and a concurrent Serve would steal the router's registration response
	// (Serve ignores response frames, so Register would block until the
	// deadline). Hence the documented order: Register, then Serve.
	if err := s.Register(conn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go func() { _ = s.Serve(conn) }()
	return s
}

// runClient execs the C++ client with the given arguments, returning its
// output, run error, and whether the context timeout fired. A context timeout
// bounds the whole run so a wedged peer cannot hang the suite; timedOut lets
// callers tell a hang apart from a clean exit.
func runClient(t *testing.T, bin string, args []string, timeout time.Duration) (stdout, stderr string, runErr error, timedOut bool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	runErr = cmd.Run()

	t.Logf("client stdout:\n%s", outBuf.String())
	if se := errBuf.String(); se != "" {
		t.Logf("client stderr:\n%s", se)
	}
	return outBuf.String(), errBuf.String(), runErr, ctx.Err() != nil
}

// checkClientRun is the shared assertion tail: no hang, clean exit, and the
// client's own "RESULT: OK" marker with no failing check.
func checkClientRun(t *testing.T, out, se string, runErr error, timedOut bool) {
	t.Helper()

	if timedOut {
		t.Errorf("client hung instead of finishing\nstdout:\n%s", out)
		return
	}
	if runErr != nil {
		t.Errorf("client failed: %v\n--- stdout ---\n%s\n--- stderr ---\n%s", runErr, out, se)
	}
	if !strings.Contains(out, "RESULT: OK") {
		t.Errorf("client did not report success; stdout:\n%s", out)
	}
	if strings.Contains(out, "FAIL:") {
		t.Errorf("client reported a failing check; stdout:\n%s", out)
	}
}

// TestCppClientThroughGoServer is the milestone-2 integration test: the
// original C++ AdsLib client talks to the Go server through the Go router,
// and every check passes.
//
// The client exercises READ_DEVICE_INFO, READ_STATE, WRITE_CONTROL (STOP/RUN
// round-trip), symbol reads by name (READ_WRITE 0xF004) and by handle
// (0xF003 handle lookup, 0xF005 read/write/read-write), clamped reads, handle
// release (0xF006), and the server's error responses (read-only write,
// write-by-name rejection, unknown symbol/handle). It exits 0 only if all of
// them succeed.
func TestCppClientThroughGoServer(t *testing.T) {
	clientBin := requireBin(t, "server_client")

	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)
	startGoServer(t, r, "", false)

	args := []string{routerNetIDStr, r.Address(), fmt.Sprint(serverPort), serverName}
	out, se, runErr, timedOut := runClient(t, clientBin, args, 90*time.Second)
	checkClientRun(t, out, se, runErr, timedOut)
}

// TestCppClientUnregisteredPort checks the router's negative path end to end:
// a client addressing a port no server registered gets ROUTERERR_NOTREGISTERED
// (0x0507) promptly — an error response, not a hang. The router answers the
// error itself (dispatch.go dispatchLocal/sendError); the Go server is not
// involved.
func TestCppClientUnregisteredPort(t *testing.T) {
	clientBin := requireBin(t, "server_client")

	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)
	// No Go server: port 852 is unregistered.

	// Negative mode: the client's first request (READ_DEVICE_INFO) must fail
	// with exactly 0x0507.
	args := []string{routerNetIDStr, r.Address(), "852", "", "0x0507"}
	out, se, runErr, timedOut := runClient(t, clientBin, args, 90*time.Second)
	checkClientRun(t, out, se, runErr, timedOut)
}

// parseNetID parses a dotted NetId, failing the test on error.
func parseNetID(t *testing.T, s string) ads.NetId {
	t.Helper()
	id, err := ads.ParseNetId(s)
	if err != nil {
		t.Fatalf("parse netid %q: %v", s, err)
	}
	return id
}
