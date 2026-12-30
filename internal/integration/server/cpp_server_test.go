//go:build cxx

// End-to-end tests: the Go AMS server driven by the
// C++ AdsLib client through the Go router.

package integration

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/router"
	"github.com/PeterZerlauth/TwinCAT/server"
	"github.com/PeterZerlauth/TwinCAT/symbol"
)

const (
	// routerNetIDStr is the Go router's identity.
	routerNetIDStr = "192.168.100.10.1.1"

	// serverPort is the Go server's static AMS port.
	serverPort = 851

	// serverName is the device name the Go server reports via
	// READ_DEVICE_INFO; the C++ client checks it.
	serverName = "GOADSSERVER"
)

// buildDir holds the C++ binaries (see cxx/build.sh).
func buildDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot determine test file location")
	}
	return filepath.Join(filepath.Dir(thisFile), "build")
}

// requireBin returns a C++ binary path, skipping the
// test when it is not built yet.
func requireBin(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(buildDir(t), name)
	if _, err := os.Stat(p); err != nil {
		t.Skipf("%s not built; run integration/server/cxx/build.sh first (%v)", name, err)
	}
	return p
}

// startRouter runs a Go router on an ephemeral port;
// Start binds synchronously.
func startRouter(t *testing.T, netID ads.NetId) *router.Router {
	t.Helper()

	r := router.NewRouterWithNetId(netID, "127.0.0.1:0")
	if err := r.Start(); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(func() { _ = r.Stop() })
	return r
}

// startGoServer creates the Go server with the layout
// the C++ client expects; registers it and serves.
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
	if err := s.AddSymbol("MAIN.nCounter", symbol.DINT, []byte{42, 0, 0, 0}); err != nil {
		t.Fatalf("AddSymbol MAIN.nCounter: %v", err)
	}
	if err := s.AddSymbol("MAIN.byFlag", symbol.BOOL, []byte{1}); err != nil {
		t.Fatalf("AddSymbol MAIN.byFlag: %v", err)
	}
	if err := s.AddReadOnlySymbol("MAIN.roConst", symbol.WORD, []byte{0x02, 0x01}); err != nil {
		t.Fatalf("AddReadOnlySymbol MAIN.roConst: %v", err)
	}
	// BIGTYPE: a raw little-endian memory image.
	if err := s.AddSymbol("MAIN.pt", symbol.BIGTYPE, []byte{1, 2, 3, 4}); err != nil {
		t.Fatalf("AddSymbol MAIN.pt: %v", err)
	}
	// STRING/WSTRING: fixed NUL-terminated buffers; the
	// buffer length IS the wire size (mirrors server tests).
	if err := s.AddSymbol("MAIN.greeting", symbol.STRING, []byte("hello\x00\x00")); err != nil {
		t.Fatalf("AddSymbol MAIN.greeting: %v", err)
	}
	if err := s.AddSymbol("MAIN.wname", symbol.WSTRING, []byte{0x68, 0x00, 0x69, 0x00, 0x00, 0x00}); err != nil {
		t.Fatalf("AddSymbol MAIN.wname: %v", err)
	}

	conn, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	t.Cleanup(func() { conn.Close() })

	// Register before Serve: both read the same conn.
	if err := s.Register(conn); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go func() { _ = s.Serve(conn) }()
	return s
}

// runClient execs the C++ client, returning output,
// run error, and timeout state.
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

// checkClientRun is the shared assertion tail: clean
// exit with "RESULT: OK" and no failing check.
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

// TestCppClientThroughGoServer: the C++ AdsLib client
// talks to the Go server through the Go router.
func TestCppClientThroughGoServer(t *testing.T) {
	clientBin := requireBin(t, "server_client")

	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)
	startGoServer(t, r, "", false)

	args := []string{routerNetIDStr, r.Address(), strconv.Itoa(serverPort), serverName}
	out, se, runErr, timedOut := runClient(t, clientBin, args, 90*time.Second)
	checkClientRun(t, out, se, runErr, timedOut)
}

// TestCppClientUnregisteredPort: an unregistered port
// gets 0x0507 promptly, not a hang.
func TestCppClientUnregisteredPort(t *testing.T) {
	clientBin := requireBin(t, "server_client")

	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)
	// No Go server: port 852 is unregistered.

	// Negative mode: the first request fails with 0x0507.
	args := []string{routerNetIDStr, r.Address(), "852", "", "0x0507"}
	out, se, runErr, timedOut := runClient(t, clientBin, args, 90*time.Second)
	checkClientRun(t, out, se, runErr, timedOut)
}

// TestCppVariableClientOOThroughGoServer: the C++ OO high-level APIs
// (AdsVariable<T>, AdsNotification, Get/SetTimeout) talk to the Go
// server through the Go router.
func TestCppVariableClientOOThroughGoServer(t *testing.T) {
	clientBin := requireBin(t, "variable_client")

	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)
	startGoServer(t, r, "", false)

	args := []string{routerNetIDStr, r.Address()}
	out, se, runErr, timedOut := runClient(t, clientBin, args, 90*time.Second)
	checkClientRun(t, out, se, runErr, timedOut)
}

// parseNetID parses a dotted NetId, failing on error.
func parseNetID(t *testing.T, s string) ads.NetId {
	t.Helper()
	id, err := ads.ParseNetId(s)
	if err != nil {
		t.Fatalf("parse netid %q: %v", s, err)
	}
	return id
}
