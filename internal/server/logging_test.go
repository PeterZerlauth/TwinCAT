package server

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
	"log/slog"
)

// Protocol-logging tests: Logging(bool) on the server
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

func TestServerLoggingSilentByDefault(t *testing.T) {
	// A fresh server logs nothing while handling frames.
	s := NewServer("TESTLOG", 851)
	out := captureStderr(t, func() {
		call(t, s, ads.CmdReadDeviceInfo, nil)
	})
	if out != "" {
		t.Fatalf("logging off but server wrote %q", out)
	}
}

func TestServerLoggingToggle(t *testing.T) {
	// Logging(true) logs each dispatched request frame.
	s := NewServer("TESTLOG", 851)
	s.Logging(slog.LevelDebug)
	out := captureStderr(t, func() {
		call(t, s, ads.CmdReadDeviceInfo, nil)
	})
	if !strings.Contains(out, "[dispatch]") {
		t.Errorf("log output missing [dispatch]; got:\n%s", out)
	}

	// Turning it back off silences the server again.
	s.Logging(slog.LevelError)
	out = captureStderr(t, func() {
		call(t, s, ads.CmdReadDeviceInfo, nil)
	})
	if out != "" {
		t.Fatalf("logging off again but server wrote %q", out)
	}
}
