package router

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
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
	if !strings.Contains(out, "[dispatch]") {
		t.Errorf("log output missing [dispatch]; got:\n%s", out)
	}

	// Turning it back off silences the router again.
	r.Logging(slog.LevelError)
	out = captureStderr(t, func() { dispatchLogging(t, r) })
	if out != "" {
		t.Fatalf("logging off again but router wrote %q", out)
	}
}
