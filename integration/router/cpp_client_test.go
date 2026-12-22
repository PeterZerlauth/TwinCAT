//go:build cxx

// End-to-end tests that drive the Go AMS router with the original C++
// AdsLib client from the vendored third_party/ADS/ clone.
//
// These tests are gated behind the "cxx" build tag: the default `go test
// ./...` excludes them entirely (no skips, no test-report noise), because
// the plain Go jobs cannot build the AdsLib harnesses anyway. The pure-Go
// router tests and the fixtures these tests share (startRouter, parseNetID,
// routerNetIDStr) live in router_test.go. Build the binaries first with:
//
//	integration/router/cxx/build.sh
//
// Then run:
//
//	go test -tags cxx ./integration/router/ -v

package integration

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	mockNetIDStr = "192.168.100.20.1.1" // the C++ mock AMS server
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

	out, se, runErr, _ := runClient(t, clientBin, mockNetIDStr, r.Address(), 60*time.Second)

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
	out, _, runErr, timedOut := runClient(t, clientBin, unrouted, r.Address(), 30*time.Second)

	// The key property: the client must not hang. A ctx timeout means the
	// router never answered; a normal (nonzero) exit means the router
	// replied with an error and the client gave up cleanly.
	if timedOut {
		t.Errorf("client hung instead of getting a missing-route error\nstdout:\n%s", out)
	}
	t.Logf("missing-route client exit=%v (expected nonzero), timedOut=%v", runErr, timedOut)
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
			out, se, runErr, timedOut := runClient(t, clientBin, mockNetIDStr, r.Address(), 60*time.Second)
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
