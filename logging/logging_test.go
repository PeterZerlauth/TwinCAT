package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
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
// test can assert the fn=emitLine attribute.
func emitLine(l *Logger) { l.Logf("hello %d", 42) }

type holder struct{}

// doIt logs from a method to assert the fn=doIt attribute.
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
	for _, want := range []string{"hello 42", "fn=emitLine"} {
		if !strings.Contains(out, want) {
			t.Fatalf("got %q, want substring %q", out, want)
		}
	}
}

func TestLoggerMethodName(t *testing.T) {
	h := &holder{}
	l := New()
	l.SetLevel(slog.LevelDebug)
	out := captureStderr(t, func() { h.doIt(l) })
	if !strings.Contains(out, "fn=doIt") {
		t.Fatalf("got %q, want substring %q", out, "fn=doIt")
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

func TestParseLevel(t *testing.T) {
	tests := []struct {
		name string
		want slog.Level
		ok   bool
	}{
		{"Trace", LevelTrace, true},
		{"trace", LevelTrace, true},
		{"DEBUG", slog.LevelDebug, true},
		{"Information", slog.LevelInfo, true},
		{"info", slog.LevelInfo, true},
		{"Warning", slog.LevelWarn, true},
		{"warn", slog.LevelWarn, true},
		{"Error", slog.LevelError, true},
		{"Critical", slog.LevelError + 4, true},
		{"", 0, false},
		{"verbose", 0, false},
	}
	for _, tt := range tests {
		got, ok := ParseLevel(tt.name)
		if ok != tt.ok || (ok && got != tt.want) {
			t.Errorf("ParseLevel(%q) = %v, %v; want %v, %v",
				tt.name, got, ok, tt.want, tt.ok)
		}
	}
}

func TestLoggerLevelRoundtrip(t *testing.T) {
	l := New()
	if got := l.Level(); got != slog.LevelError {
		t.Fatalf("default level = %v, want Error", got)
	}
	l.SetLevel(slog.LevelWarn)
	if got := l.Level(); got != slog.LevelWarn {
		t.Fatalf("level = %v, want Warn", got)
	}
	if l.Enabled() {
		t.Fatal("Warn level must disable Debug traces")
	}
	l.SetLevel(slog.LevelDebug)
	if !l.Enabled() {
		t.Fatal("Debug level must enable traces")
	}
}

func TestNewWriterLevelGating(t *testing.T) {
	var b strings.Builder
	l := NewWriter(&b, slog.LevelInfo)
	l.Debug("dbg")
	l.Logf("trace %d", 1) // Debug-level trace: suppressed
	l.Info("inf")
	out := b.String()
	if strings.Contains(out, "dbg") || strings.Contains(out, "trace") {
		t.Fatalf("Info-level logger leaked Debug records: %q", out)
	}
	if !strings.Contains(out, "INFO  inf") {
		t.Fatalf("Info record missing: %q", out)
	}
}

func TestLoggerOperationalLevels(t *testing.T) {
	var b strings.Builder
	l := NewWriter(&b, slog.LevelDebug)
	l.Debug("dbg")
	l.Info("inf")
	l.Warn("wrn")
	l.Error("err")
	out := b.String()
	for _, want := range []string{
		"DEBUG dbg", "INFO  inf", "WARN  wrn", "ERROR err",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

func TestLoggerFileAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "ads.log")
	l, err := OpenFile(path, slog.LevelInfo)
	if err != nil {
		t.Fatal(err)
	}
	l.Info("first")
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	// Reopening appends rather than truncates.
	l2, err := OpenFile(path, slog.LevelInfo)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l2.Close() }()
	l2.Info("second")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if !strings.Contains(s, "first") || !strings.Contains(s, "second") {
		t.Fatalf("log file = %q", s)
	}
	// Close on a logger without a file is a no-op.
	var zero Logger
	if err := zero.Close(); err != nil {
		t.Fatalf("zero Close: %v", err)
	}
}

// TestLevelName maps every known level to its .NET-style
// name; unknown levels render as "Level(n)".
func TestLevelName(t *testing.T) {
	cases := []struct {
		level slog.Level
		want  string
	}{
		{LevelTrace, "Trace"},
		{slog.LevelDebug, "Debug"},
		{slog.LevelInfo, "Information"},
		{slog.LevelWarn, "Warning"},
		{slog.LevelError, "Error"},
		{slog.LevelError + 4, "Critical"},
		{slog.LevelDebug - 8, "Level(-12)"},
	}
	for _, c := range cases {
		if got := LevelName(c.level); got != c.want {
			t.Errorf("LevelName(%d) = %q, want %q", int(c.level), got, c.want)
		}
	}
}

// TestLineHandlerFormat pins the single-line layout:
// "<time> LEVEL message key=value ...".
func TestLineHandlerFormat(t *testing.T) {
	var b strings.Builder
	l := NewWriter(&b, slog.LevelDebug)
	l.Info("route added", "netid", "192.168.56.1.1.1", "port", 851)
	out := b.String()
	if !strings.HasSuffix(out, "\n") || strings.Count(out, "\n") != 1 {
		t.Fatalf("record must be exactly one line: %q", out)
	}
	line := strings.TrimSuffix(out, "\n")
	stamp := line[:len(timeLayout)]
	if _, err := time.ParseInLocation(timeLayout, stamp, time.Local); err != nil {
		t.Fatalf("bad stamp %q: %v", stamp, err)
	}
	for _, want := range []string{
		"INFO  route added", "netid=192.168.56.1.1.1", "port=851",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("missing %q in %q", want, line)
		}
	}
}

// TestLineHandlerLevels pins the padded level tags,
// including Trace and Critical.
func TestLineHandlerLevels(t *testing.T) {
	var b strings.Builder
	var lv slog.LevelVar
	lv.Set(LevelTrace)
	lg := slog.New(newLineHandler(&b, &lv))
	lg.Log(context.Background(), LevelTrace, "trace line")
	lg.Log(context.Background(), slog.LevelError+4, "critical line")
	out := b.String()
	for _, want := range []string{"TRACE trace line", "CRIT  critical line"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

// TestLineHandlerQuoting pins logfmt-style value
// quoting: bare when safe, quoted otherwise.
func TestLineHandlerQuoting(t *testing.T) {
	var b strings.Builder
	l := NewWriter(&b, slog.LevelInfo)
	l.Info("m", "bare", "plain", "spaced", "a b", "empty", "",
		"quoted", `x"y`)
	out := b.String()
	for _, want := range []string{
		"bare=plain", `spaced="a b"`, `empty=""`, `quoted="x\"y"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

// TestLineHandlerGroupsAndAttrs pins WithGroup and
// WithAttrs key rendering.
func TestLineHandlerGroupsAndAttrs(t *testing.T) {
	var b strings.Builder
	var lv slog.LevelVar
	lv.Set(slog.LevelInfo)
	lg := slog.New(newLineHandler(&b, &lv))
	lg.With("a", 1).WithGroup("tls").Info("listening", "port", 48898)
	if want := "listening a=1 tls.port=48898"; !strings.Contains(b.String(), want) {
		t.Fatalf("missing %q in %q", want, b.String())
	}
}
