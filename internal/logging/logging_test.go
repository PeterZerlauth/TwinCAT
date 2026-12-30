package logging

import (
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
)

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

// emitLine logs from a package-level function so the
// test can assert the [emitLine] prefix.
func emitLine(l *Logger) { l.Logf("hello %d", 42) }

type holder struct{}

// doIt logs from a method to assert the [doIt] prefix.
func (h *holder) doIt(l *Logger) { l.Logf("method") }

func TestLoggerSilentWhenDisabled(t *testing.T) {
	l := New()
	if l.Enabled() {
		t.Fatal("fresh logger must be disabled")
	}
	var zero Logger
	out := captureStderr(t, func() {
		l.Logf("secret %d", 1)
		zero.Logf("secret")
	})
	if out != "" {
		t.Fatalf("disabled logger wrote %q", out)
	}
}

func TestLoggerPrintsFunctionName(t *testing.T) {
	l := New()
	l.SetLevel(slog.LevelDebug)
	if !l.Enabled() {
		t.Fatal("SetLevel(Debug) not reflected")
	}
	out := captureStderr(t, func() { emitLine(l) })
	if want := "[emitLine] hello 42\n"; out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestLoggerMethodName(t *testing.T) {
	h := &holder{}
	l := New()
	l.SetLevel(slog.LevelDebug)
	out := captureStderr(t, func() { h.doIt(l) })
	if want := "[doIt] method\n"; out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestLoggerToggleOffSilences(t *testing.T) {
	l := New()
	l.SetLevel(slog.LevelDebug)
	l.SetLevel(slog.LevelError)
	out := captureStderr(t, func() { emitLine(l) })
	if out != "" {
		t.Fatalf("logger off but wrote %q", out)
	}
}

func TestLoggerConcurrentToggle(t *testing.T) {
	l := New()
	captureStderr(t, func() {
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 100; j++ {
					l.SetLevel(slog.LevelDebug)
					_ = l.Enabled()
					l.Logf("race %d", j)
				}
			}()
		}
		wg.Wait()
	})
}
