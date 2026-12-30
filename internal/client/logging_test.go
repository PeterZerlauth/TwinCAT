package client

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PeterZerlauth/TwinCAT/internal/ads"
	"log/slog"
)

// Protocol-logging tests: Logging(bool) on the client
// toggles its own logger; call sites stay silent when off.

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

// loggingReadHandler answers CmdRead with four bytes.
func loggingReadHandler(hdr ads.Header, payload []byte) *fakeResp {
	if hdr.CmdId == ads.CmdRead {
		return &fakeResp{payload: readDataPayload([]byte{1, 2, 3, 4})}
	}
	return nil
}

func TestClientLoggingSilentByDefault(t *testing.T) {
	// A fresh client logs nothing: Connect and a full
	// request/response cycle stay off the console.
	c := newFakeClient(t, time.Second, loggingReadHandler)
	out := captureStderr(t, func() {
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Errorf("Connect: %v", err)
		}
		if _, err := c.ReadByHandle(1, 4); err != nil {
			t.Errorf("ReadByHandle: %v", err)
		}
	})
	if out != "" {
		t.Fatalf("logging off but client wrote %q", out)
	}
}

func TestClientLoggingToggle(t *testing.T) {
	// Logging(true) turns on console output: the target
	// bind and the request/response frames are logged.
	c := newFakeClient(t, time.Second, loggingReadHandler)
	c.Logging(slog.LevelDebug)
	out := captureStderr(t, func() {
		if err := c.Connect(mustTestNetId(t).String(), 851); err != nil {
			t.Errorf("Connect: %v", err)
		}
		if _, err := c.ReadByHandle(1, 4); err != nil {
			t.Errorf("ReadByHandle: %v", err)
		}
	})
	for _, want := range []string{"[Connect]", "[roundTrip] ->", "[roundTrip] <-"} {
		if !strings.Contains(out, want) {
			t.Errorf("log output missing %q; got:\n%s", want, out)
		}
	}

	// Turning it back off silences the client again.
	c.Logging(slog.LevelError)
	out = captureStderr(t, func() {
		if _, err := c.ReadByHandle(1, 4); err != nil {
			t.Errorf("ReadByHandle: %v", err)
		}
	})
	if out != "" {
		t.Fatalf("logging off again but client wrote %q", out)
	}
}
