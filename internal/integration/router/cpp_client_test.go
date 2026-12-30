//go:build cxx

// End-to-end tests: the Go router driven by the C++
// AdsLib client (cxx build tag).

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

// buildDir holds the C++ test binaries (see build.sh).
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
		t.Skipf("%s not built; run integration/router/cxx/build.sh first (%v)", name, err)
	}
	return p
}

// startMock launches mock_server on an ephemeral port;
// the bound port comes from the mock's stdout.
func startMock(t *testing.T, bin, netID string) string {
	t.Helper()

	cmd := exec.Command(bin, "--listen", "127.0.0.1:0", "--netid", netID)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("mock stdout pipe: %v", err)
	}
	// Mock logs go to a file (dup2'd into the child).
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

// readMockPort reads the mock's "MOCK_PORT=<n>" line,
// failing if it does not arrive.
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

// runClient execs the C++ client, returning output,
// run error, and timeout state.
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

// TestCppClientThroughRouter: the C++ AdsLib client
// round-trips every command through the Go router.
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

// TestCppClientMissingRoute: unrouted targets get a
// prompt error response, not a hang.
func TestCppClientMissingRoute(t *testing.T) {
	clientBin := requireBin(t, "client")

	routerNetID := parseNetID(t, routerNetIDStr)
	r := startRouter(t, routerNetID) // no routes seeded at all

	const unrouted = "10.99.99.99.1.1"
	out, _, runErr, timedOut := runClient(t, clientBin, unrouted, r.Address(), 30*time.Second)

	// The key property: the client must not hang.
	if timedOut {
		t.Errorf("client hung instead of getting a missing-route error\nstdout:\n%s", out)
	}
	t.Logf("missing-route client exit=%v (expected nonzero), timedOut=%v", runErr, timedOut)
}

// TestRouterConcurrentClients runs several C++ clients.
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
