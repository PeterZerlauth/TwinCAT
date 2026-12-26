//go:build cxx

// Tests drive the Go client to a C++ mock.
// They are gated behind the cxx build tag.
package integration

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"github.com/PeterZerlauth/TwinCAT/client"
	"github.com/PeterZerlauth/TwinCAT/router"
)

const (
	// mockNetIDStr is the mock's AMS identity.
	mockNetIDStr = "192.168.100.20.1.1"

	// mockPort is the mock's AMS port; any works.
	mockPort = 851
)

// buildDir holds the C++ test binary directory.
func buildDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot determine test file location")
	}
	return filepath.Join(filepath.Dir(thisFile), "build")
}

// requireBin returns the mock_server binary path,
// skipping the test if it is not built.
func requireBin(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(buildDir(t), name)
	if _, err := os.Stat(p); err != nil {
		t.Skipf("%s not built; run integration/client/cxx/build.sh first (%v)", name, err)
	}
	return p
}

// startMock launches mock_server on a free port.
// Bound port comes from the mock's stdout.
func startMock(t *testing.T, bin, netID string) string {
	t.Helper()

	cmd := exec.Command(bin, "--listen", "127.0.0.1:0", "--netid", netID)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("mock stdout pipe: %v", err)
	}
	// Log file is dup2'd into the child (no race).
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

// readMockPort reads the mock's MOCK_PORT line.
// Fails the test if it never arrives.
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

// startCppMock launches the mock and a router.
// It returns the router to dial.
func startCppMock(t *testing.T) *router.Router {
	t.Helper()
	bin := requireBin(t, "mock_server")
	mockAddr := startMock(t, bin, mockNetIDStr)

	r := startRouter(t, parseNetID(t, routerNetIDStr))
	if err := r.AddRoute(parseNetID(t, mockNetIDStr), mockAddr); err != nil {
		t.Fatalf("add route to mock: %v", err)
	}
	return r
}

// newMockClient dials the router, binds the mock.
func newMockClient(t *testing.T, r *router.Router) *client.Client {
	t.Helper()
	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("client dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(mockNetIDStr, mockPort); err != nil {
		t.Fatalf("client connect: %v", err)
	}
	return c
}

// TestCppMockRoundTrip: info, state, store/read.
// Plus pattern fallback and read clamping.
func TestCppMockRoundTrip(t *testing.T) {
	r := startCppMock(t)
	c := newMockClient(t, r)

	t.Run("device info", func(t *testing.T) {
		di, err := c.ReadDeviceInfo()
		if err != nil {
			t.Fatalf("ReadDeviceInfo: %v", err)
		}
		if di.Name != "MockAMSserver" || di.Version != 1 ||
			di.Revision != 1 || di.Build != 1000 {
			t.Errorf("device info = %+v, want MockAMSserver v1 r1 build 1000", di)
		}
	})

	t.Run("state", func(t *testing.T) {
		st, err := c.GetState()
		if err != nil {
			t.Fatalf("GetState: %v", err)
		}
		if st.AdsState != ads.StateRun || st.DevState != 0 {
			t.Errorf("state = %+v, want run (5) / 0", st)
		}
		// WRITE_CONTROL is ack-only on the mock.
		if err := c.SetState(client.State{AdsState: ads.StateRun}); err != nil {
			t.Errorf("SetState: %v", err)
		}
	})

	t.Run("write then read round trip", func(t *testing.T) {
		want := []byte{0xDE, 0xAD, 0xBE, 0xEF}
		if err := c.WriteRaw(0xF003, 100, want); err != nil {
			t.Fatalf("WriteRaw: %v", err)
		}
		got, err := c.ReadRaw(0xF003, 100, 4)
		if err != nil {
			t.Fatalf("ReadRaw: %v", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("read = %X, want %X", got, want)
		}
	})

	t.Run("read clamps to requested size", func(t *testing.T) {
		got, err := c.ReadRaw(0xF003, 100, 2)
		if err != nil {
			t.Fatalf("ReadRaw: %v", err)
		}
		if want := []byte{0xDE, 0xAD}; !bytes.Equal(got, want) {
			t.Errorf("read = %X, want %X", got, want)
		}
	})

	t.Run("overwrite stores new bytes", func(t *testing.T) {
		// The mock stores exactly what was written;
		// the read returns 1 byte, not 4.
		if err := c.WriteRaw(0xF003, 100, []byte{0x01}); err != nil {
			t.Fatalf("WriteRaw: %v", err)
		}
		got, err := c.ReadRaw(0xF003, 100, 4)
		if err != nil {
			t.Fatalf("ReadRaw: %v", err)
		}
		if want := []byte{0x01}; !bytes.Equal(got, want) {
			t.Errorf("read = %X, want %X", got, want)
		}
	})

	t.Run("pattern fallback for unstored keys", func(t *testing.T) {
		got, err := c.ReadRaw(0xF001, 200, 4)
		if err != nil {
			t.Fatalf("ReadRaw: %v", err)
		}
		want := []byte{0xA0, 0xA1, 0xA2, 0xA3}
		if !bytes.Equal(got, want) {
			t.Errorf("read = %X, want deterministic pattern %X", got, want)
		}
	})

	t.Run("zero-length read", func(t *testing.T) {
		got, err := c.ReadRaw(0xF001, 201, 0)
		if err != nil {
			t.Fatalf("ReadRaw: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("read = %X, want empty", got)
		}
	})
}

// TestCppMockMissingRoute: unrouted NetIds fail fast,
// with the router's missing-route error.
func TestCppMockMissingRoute(t *testing.T) {
	r := startRouter(t, parseNetID(t, routerNetIDStr))
	c, err := client.Dial(r.Address())
	if err != nil {
		t.Fatalf("client dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect("10.99.0.1.1.1", mockPort); err != nil {
		t.Fatalf("client connect: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		_, err := c.ReadRaw(0xF003, 0, 4)
		errCh <- err
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, ads.ErrMissingRoute) {
			t.Errorf("Read to unrouted NetId: err = %v, want missing route", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Read to unrouted NetId hung; the router should answer ErrMissingRoute promptly")
	}
}
