// End-to-end tests that drive the Go AMS router with the original C++
// AdsLib client from the vendored ADS/ clone.
//
// These tests skip themselves (runtime skip) when the C++ binaries have not
// been built, so the default `go test ./...` stays green and fast without a
// C++ toolchain. Build them first with:
//
//	integration/router/cxx/build.sh
//
// Then run:
//
//	go test ./integration/router/ -v

package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PeterZerlauth/Beckhoff/ads"
	"github.com/PeterZerlauth/Beckhoff/router"
)

const (
	mockNetIDStr   = "192.168.100.20.1.1" // the C++ mock AMS server
	routerNetIDStr = "192.168.100.10.1.1" // the Go router
)

// buildDir is the directory holding the C++ test binaries (see build.sh).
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
		t.Skipf("%s not built; run integration/router/cxx/build.sh first (%v)", name, err)
	}
	return p
}

// startMock launches mock_server on an ephemeral port and returns its listen
// address. The actually-bound port is read from the mock's stdout
// ("MOCK_PORT=<n>"), so there is no port-selection race.
func startMock(t *testing.T, bin, netID string) string {
	t.Helper()

	cmd := exec.Command(bin, "--listen", "127.0.0.1:0", "--netid", netID)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("mock stdout pipe: %v", err)
	}
	// Capture the mock's logs to a file (an *os.File is dup2'd straight into
	// the child, so there is no copy goroutine and no read/write race).
	errFile, err := os.CreateTemp(t.TempDir(), "mock-stderr-*.log")
	if err != nil {
		t.Fatalf("mock stderr temp file: %v", err)
	}
	cmd.Stderr = errFile

	if err := cmd.Start(); err != nil {
		t.Fatalf("start mock_server: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = errFile.Close()
	})

	port := readMockPort(t, stdout)
	return fmt.Sprintf("127.0.0.1:%d", port)
}

// readMockPort reads the "MOCK_PORT=<n>" line the mock prints once bound,
// failing the test if it does not arrive within a few seconds.
func readMockPort(t *testing.T, stdout io.Reader) int {
	t.Helper()

	type result struct {
		port int
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		br := bufio.NewReader(stdout)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				ch <- result{0, err}
				return
			}
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "MOCK_PORT=") {
				n, convErr := strconv.Atoi(strings.TrimPrefix(line, "MOCK_PORT="))
				ch <- result{n, convErr}
				return
			}
		}
	}()

	select {
	case res := <-ch:
		if res.err != nil || res.port <= 0 {
			t.Fatalf("mock_server did not report a usable port: %v", res.err)
		}
		return res.port
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for mock_server to report its port")
		return 0
	}
}

// startRouter runs a Go router in-process on an ephemeral 127.0.0.1 port and
// waits until it is listening.
func startRouter(t *testing.T, netID ads.NetId) *router.Router {
	t.Helper()

	r := router.NewRouter(netID, "127.0.0.1:0")
	go func() { _ = r.ListenAndServe() }()
	t.Cleanup(func() { _ = r.Close() })

	deadline := time.Now().Add(2 * time.Second)
	for r.Addr() == "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if r.Addr() == "" {
		t.Fatal("router listener did not come up")
	}
	return r
}

// runClient execs the C++ client with the given target NetId and router
// address, returning its output, run error, and whether the context timeout
// fired. A context timeout bounds the whole run so a wedged peer cannot hang
// the suite; timedOut lets callers tell a hang apart from a clean exit.
func runClient(t *testing.T, clientBin, targetNetID, routerAddr string, timeout time.Duration) (stdout, stderr string, runErr error, timedOut bool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, clientBin, targetNetID, routerAddr)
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

// TestCppClientThroughRouter is the headline integration test: the original
// C++ AdsLib client talks to the Go router, which forwards to the C++ mock
// AMS server, and every request round-trips successfully.
//
//	client (C++ AdsLib) -> Go router (:ephemeral) -> mock_server (C++)
//
// The client exercises READ_DEVICE_INFO, READ_STATE, WRITE, and READ (both
// the write/read-back path and the mock's pattern fallback) and exits 0 only
// if all of them succeed.
func TestCppClientThroughRouter(t *testing.T) {
	mockBin := requireBin(t, "mock_server")
	clientBin := requireBin(t, "client")

	mockNetID := parseNetID(t, mockNetIDStr)
	routerNetID := parseNetID(t, routerNetIDStr)

	mockAddr := startMock(t, mockBin, mockNetIDStr)
	r := startRouter(t, routerNetID)

	if err := r.AddRoute(mockNetID, mockAddr); err != nil {
		t.Fatalf("AddRoute(%s -> %s): %v", mockNetIDStr, mockAddr, err)
	}

	out, se, runErr, _ := runClient(t, clientBin, mockNetIDStr, r.Addr(), 60*time.Second)

	if runErr != nil {
		t.Errorf("client failed: %v\n--- stdout ---\n%s\n--- stderr ---\n%s", runErr, out, se)
		return
	}
	if !strings.Contains(out, "RESULT: OK") {
		t.Errorf("client did not report success; stdout:\n%s", out)
	}
	if strings.Contains(out, "FAIL:") {
		t.Errorf("client reported a failing check; stdout:\n%s", out)
	}
}

// TestCppClientMissingRoute checks the negative path: a client whose target
// NetId has no route gets a prompt error response, not a hang. The router
// answers ErrMissingRoute, AdsLib surfaces it, and the client exits nonzero
// well within the timeout.
func TestCppClientMissingRoute(t *testing.T) {
	clientBin := requireBin(t, "client")

	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID) // no routes seeded at all

	const unrouted = "10.99.99.99.1.1"
	out, _, runErr, timedOut := runClient(t, clientBin, unrouted, r.Addr(), 30*time.Second)

	// The key property: the client must not hang. A ctx timeout means the
	// router never answered; a normal (nonzero) exit means the router
	// replied with an error and the client gave up cleanly.
	if timedOut {
		t.Errorf("client hung instead of getting a missing-route error\nstdout:\n%s", out)
	}
	t.Logf("missing-route client exit=%v (expected nonzero), timedOut=%v", runErr, timedOut)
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

// TestRouterResync verifies Requirement R6: after a malformed frame the
// router must resync on the next bytes and keep serving the same conn.
//
// Two malformed shapes are injected, each fully framed so the skip is
// deterministic (DecodeFrame consumes exactly 6+tcpLen bytes in both
// cases):
//
//  1. a frame too short to hold the AoE header (tcpLen < 32) — skipped
//     entirely;
//  2. a complete frame whose AoE Length disagrees with the TCP framing
//     length — the whole frame is skipped.
//
// A valid control frame follows; the test passes only if the router answers
// it, proving the reader resynced instead of wedging or misframing.
func TestRouterResync(t *testing.T) {
	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)

	conn, err := net.Dial("tcp", r.Addr())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))

	// 1. Too-short frame: tcpLen = 10 < 32, followed by 10 junk bytes.
	short := make([]byte, 6+10)
	binary.LittleEndian.PutUint32(short[2:6], 10)
	for i := 6; i < len(short); i++ {
		short[i] = 0xAA
	}
	if _, err := conn.Write(short); err != nil {
		t.Fatalf("write short frame: %v", err)
	}

	// 2. Complete frame with a lying AoE Length: tcpLen says 42 (32+10) but
	// the header claims a 100-byte payload.
	h := ads.Header{
		SourceNetId: routerNetID,
		SourcePort:  30000,
		CmdId:       ads.CmdRead,
		InvokeId:    1,
		Length:      100, // mismatch on purpose; EncodeFrame does not rewrite it
	}
	if _, err := conn.Write(ads.EncodeFrame(h, make([]byte, 10))); err != nil {
		t.Fatalf("write mismatched frame: %v", err)
	}

	// 3. Valid control frame: must be answered after the resync.
	openPay := ads.OpenPortRequest{NetId: routerNetID}.Encode()
	req := ads.Header{
		SourceNetId: routerNetID,
		SourcePort:  30000,
		CmdId:       ads.CmdOpenPort,
		InvokeId:    77,
		Length:      uint32(len(openPay)),
	}
	if _, err := conn.Write(ads.EncodeFrame(req, openPay)); err != nil {
		t.Fatalf("write valid frame: %v", err)
	}

	hdr, payload, err := ads.DecodeFrame(conn)
	if err != nil {
		t.Fatalf("router did not answer the valid frame after resync: %v", err)
	}
	if hdr.CmdId != ads.CmdOpenPort || hdr.InvokeId != 77 || hdr.StateFlags != ads.StateFlagResponse {
		t.Fatalf("first answered frame = %+v, want the response to invoke 77", hdr)
	}
	or, err := ads.ParseOpenPortResponse(payload)
	if err != nil || or.Result != 0 {
		t.Fatalf("open response = %+v, %v; want result 0", or, err)
	}
}

// TestRouterOOMGuard verifies the router rejects frames declaring more than
// MaxFrameSize: it must refuse the frame before allocating anything and drop
// the conn, so the client sees a clean EOF — not a hang, not a partial read.
func TestRouterOOMGuard(t *testing.T) {
	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)

	conn, err := net.Dial("tcp", r.Addr())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer conn.Close()

	// Declare a payload one byte over MaxFrameSize. Only the 6-byte TCP
	// header is sent; the router must refuse on the declared length alone.
	buf := make([]byte, 6)
	binary.LittleEndian.PutUint32(buf[2:6], uint32(ads.HeaderSize+ads.MaxFrameSize+1))
	if _, err := conn.Write(buf); err != nil {
		t.Fatalf("write giant length: %v", err)
	}

	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	one := make([]byte, 1)
	_, err = conn.Read(one)
	switch {
	case err == nil:
		t.Fatal("router sent data after an oversize frame")
	case errors.Is(err, io.EOF):
		// Router rejected the frame and closed the conn: expected.
	case isTimeout(err):
		t.Fatal("router kept the conn open after an oversize frame")
	default:
		t.Fatalf("read after oversize frame = %v, want EOF", err)
	}
}

// TestRouterConcurrentClients launches multiple C++ clients in parallel.
func TestRouterConcurrentClients(t *testing.T) {
	mockBin := requireBin(t, "mock_server")
	clientBin := requireBin(t, "client")

	mockNetID := parseNetID(t, mockNetIDStr)
	routerNetID := parseNetID(t, routerNetIDStr)

	mockAddr := startMock(t, mockBin, mockNetIDStr)
	r := startRouter(t, routerNetID)
	_ = r.AddRoute(mockNetID, mockAddr)

	const numClients = 5
	var wg sync.WaitGroup

	for i := 0; i < numClients; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			out, se, runErr, timedOut := runClient(t, clientBin, mockNetIDStr, r.Addr(), 60*time.Second)
			if timedOut {
				t.Errorf("client %d hung", id)
				return
			}
			if runErr != nil || !strings.Contains(out, "RESULT: OK") {
				t.Errorf("client %d failed: runErr=%v, stdout=\n%s, stderr=\n%s", id, runErr, out, se)
			}
		}(i)
	}

	wg.Wait()
}

// TestRouterPeerFailure covers the route-exists-but-peer-dead case: a route
// is registered for a NetId whose gateway is already gone (the no-route case
// is TestCppClientMissingRoute). The router's re-dial must fail fast and the
// client must get an ErrMissingRoute error response promptly — not a hang.
func TestRouterPeerFailure(t *testing.T) {
	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID)

	// A listening socket that is closed immediately: the gateway address is
	// valid syntax but nothing is behind it, so every dial gets refused.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	deadAddr := ln.Addr().String()
	ln.Close()

	const deadNetIDStr = "192.168.100.30.1.1"
	deadNetID := parseNetID(t, deadNetIDStr)
	// AddRoute dials immediately; the failure is expected and not fatal —
	// the route stays registered and the dispatcher re-dials on first use.
	_ = r.AddRoute(deadNetID, deadAddr)

	conn, err := net.Dial("tcp", r.Addr())
	if err != nil {
		t.Fatalf("dial router: %v", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))

	// A read addressed at the dead peer.
	req := ads.Header{
		TargetNetId: deadNetID,
		TargetPort:  851,
		SourceNetId: routerNetID,
		SourcePort:  30000,
		CmdId:       ads.CmdRead,
		InvokeId:    99,
		Length:      2,
	}
	if _, err := conn.Write(ads.EncodeFrame(req, []byte("go"))); err != nil {
		t.Fatalf("write request: %v", err)
	}

	hdr, _, err := ads.DecodeFrame(conn)
	if err != nil {
		t.Fatalf("no error response for dead peer (router hung?): %v", err)
	}
	if hdr.StateFlags != ads.StateFlagResponse {
		t.Fatalf("response state flags = 0x%04X, want a response", hdr.StateFlags)
	}
	if hdr.ErrorCode != uint32(ads.ErrMissingRoute.Code) {
		t.Fatalf("error code = 0x%04X, want 0x%04X (missing route)",
			hdr.ErrorCode, uint32(ads.ErrMissingRoute.Code))
	}
	if hdr.InvokeId != 99 {
		t.Fatalf("invoke id = %d, want 99", hdr.InvokeId)
	}
}

func isTimeout(err error) bool {
	if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		return true
	}
	return false
}

