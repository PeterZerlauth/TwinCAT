package router

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/ads"
	"log/slog"
)

// Protocol-logging tests: Logging(bool) on the router
// toggles its own logger; dispatch stays silent when off.

// captureStderr runs fn with os.Stderr redirected and
// returns everything written.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stderr = w
	defer func() { os.Stderr = old }()
	fn()
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(data)
}

// dispatchLogging drives one local dispatch; the target
// port is unregistered, so the router answers an error.
func dispatchLogging(t *testing.T, r *Router) {
	t.Helper()
	ac, _ := newPipeConn()
	ac.port = 30000
	hdr := requestHeader(ads.CmdRead, 7, testNetId, 851, 30000, []byte("data"))
	r.dispatch(ac, hdr, []byte("data"))
}

func TestRouterLoggingSilentByDefault(t *testing.T) {
	// A fresh router logs nothing while dispatching.
	r := newTestRouter()
	out := captureStderr(t, func() { dispatchLogging(t, r) })
	if out != "" {
		t.Fatalf("logging off but router wrote %q", out)
	}
}

func TestRouterLoggingToggle(t *testing.T) {
	// Logging(true) logs each dispatched request frame.
	r := newTestRouter()
	r.Logging(slog.LevelDebug)
	out := captureStderr(t, func() { dispatchLogging(t, r) })
	if !strings.Contains(out, "fn=dispatch") {
		t.Errorf("log output missing fn=dispatch; got:\n%s", out)
	}

	// Turning it back off silences the router again.
	r.Logging(slog.LevelError)
	out = captureStderr(t, func() { dispatchLogging(t, r) })
	if out != "" {
		t.Fatalf("logging off again but router wrote %q", out)
	}
}

func TestRouterLoggingFile(t *testing.T) {
	// A config Logging.File routes traces to the file.
	dir := t.TempDir()
	logPath := filepath.Join(dir, "ads-router.log")
	cfgPath := filepath.Join(dir, "config.json")
	cfg := fmt.Sprintf(`{"AmsRouter": {"Logging": {"Level": "Debug", "File": %q}}}`, logPath)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := NewRouter(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	dispatchLogging(t, r)
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "fn=dispatch") {
		t.Fatalf("log file missing fn=dispatch: %q", data)
	}
}

func TestRouterLogFileLifecycle(t *testing.T) {
	// Start/Stop operational records land in the file.
	// A probe listener reserves a port the router then binds.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatal("probe listener is not TCP")
	}
	port := addr.Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "ads-router.log")
	cfgPath := filepath.Join(dir, "config.json")
	cfg := fmt.Sprintf(`{"AmsRouter": {"TcpPort": %d, "Logging": {"Level": "Information", "File": %q}}}`, port, logPath)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := NewRouter(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{"router listening", "router stopped"} {
		if !strings.Contains(s, want) {
			t.Errorf("log file missing %q: %q", want, s)
		}
	}
}
