// Tests for the adsrouter CLI: config error paths (missing file, bad JSON,
// bad NetId), bind conflicts surfacing as a clean error, and the
// signal-driven shutdown — run must return nil after SIGTERM once the
// router is observably serving.
package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// writeConfig writes a router config with the given TCP port to a temp file
// and returns its path. TcpPort must be a real port: the router config maps
// 0 to the default 48898 (router.ParseConfig), not to an ephemeral port.
func writeConfig(t *testing.T, tcpPort int) string {
	t.Helper()
	cfg := fmt.Sprintf(`{
  "AmsRouter": {
    "Name": "TestRouter",
    "NetId": "192.168.100.10.1.1",
    "TcpPort": %d
  }
}`, tcpPort)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestRunConfigErrors(t *testing.T) {
	sigCh := make(chan os.Signal, 1)
	defer close(sigCh) // unblock run's signal goroutine if one started

	t.Run("missing file", func(t *testing.T) {
		err := run(filepath.Join(t.TempDir(), "nope.json"), sigCh)
		if err == nil || !strings.Contains(err.Error(), "load config") {
			t.Errorf("run(missing) = %v, want a load-config error", err)
		}
	})

	t.Run("bad json", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
			t.Fatalf("write config: %v", err)
		}
		err := run(path, sigCh)
		if err == nil || !strings.Contains(err.Error(), "bad config") {
			t.Errorf("run(bad json) = %v, want a bad-config error", err)
		}
	})

	t.Run("bad netid", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		cfg := `{"AmsRouter": {"Name": "X", "NetId": "999.1.1.1.1.1", "TcpPort": 12345}}`
		if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
			t.Fatalf("write config: %v", err)
		}
		err := run(path, sigCh)
		if err == nil || !strings.Contains(err.Error(), "invalid net id") {
			t.Errorf("run(bad netid) = %v, want an invalid-net-id error", err)
		}
	})
}

// freePort grabs a TCP port the kernel considers free and releases it, so
// the next bind can use it. There is an inherent race window, acceptable
// for tests.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatalf("close probe listener: %v", err)
	}
	return port
}

func TestRunBindError(t *testing.T) {
	// Occupy the port the router is about to bind (the router binds the
	// ":port" wildcard form, so hold the same address) — run must surface
	// the bind failure instead of wedging.
	port := freePort(t)
	hog, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Skipf("cannot hold port %d: %v", port, err)
	}
	defer hog.Close()

	errCh := make(chan error, 1)
	go func() { errCh <- run(writeConfig(t, port), make(chan os.Signal, 1)) }()
	select {
	case err := <-errCh:
		// Match the errno, not its message: Windows words the same
		// failure differently ("Only one usage of each socket address…")
		// and reports it as WSAEADDRINUSE, not syscall.EADDRINUSE.
		if err == nil || !isAddrInUse(err) {
			t.Errorf("run on occupied port = %v, want an address-in-use error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return on a bind conflict")
	}
}

// wsaEAddrInUse is winsock's WSAEADDRINUSE — the errno a bind on a taken
// address actually fails with on Windows. Go's Windows errno table defines
// syscall.EADDRINUSE as a synthetic APPLICATION_ERROR-range constant
// (string "address already in use") that no syscall ever returns, so
// matching it — or the error's message — never fires there.
const wsaEAddrInUse = syscall.Errno(10048)

// isAddrInUse reports whether err is an address-in-use bind failure, on
// every platform.
func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, wsaEAddrInUse)
}

func TestRunSignalShutdown(t *testing.T) {
	port := freePort(t)
	sigCh := make(chan os.Signal, 1)
	errCh := make(chan error, 1)
	go func() { errCh <- run(writeConfig(t, port), sigCh) }()

	// The router must be observably serving before the signal: bind() does
	// not consult the closing state, so a Stop that lands before the bind
	// would orphan the fresh listener and Run would hang.
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, derr := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if derr == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("router never came up on port %d: %v", port, derr)
		}
		time.Sleep(10 * time.Millisecond)
	}

	sigCh <- syscall.SIGTERM
	select {
	case err := <-errCh:
		if err != nil {
			t.Errorf("run after signal = %v, want nil (clean shutdown)", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after the signal")
	}
}
