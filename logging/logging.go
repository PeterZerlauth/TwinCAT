// Package logging is the shared protocol logger for client,
// server, and router. Information by default; see Logger.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// LevelTrace is the .NET-style Trace level, one step
// below slog's Debug. Configs accept it; nothing emits
// at it yet.
const LevelTrace = slog.LevelDebug - 4

// ParseLevel maps a case-insensitive .NET-style level
// name to a slog.Level: Trace, Debug, Information/Info,
// Warning/Warn, Error, Critical.
func ParseLevel(name string) (slog.Level, bool) {
	switch strings.ToLower(name) {
	case "trace":
		return LevelTrace, true
	case "debug":
		return slog.LevelDebug, true
	case "information", "info":
		return slog.LevelInfo, true
	case "warning", "warn":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	case "critical":
		return slog.LevelError + 4, true
	}
	return 0, false
}

// LevelName maps a slog.Level to its .NET-style
// name; unknown values render as "Level(n)".
func LevelName(level slog.Level) string {
	switch level {
	case LevelTrace:
		return "Trace"
	case slog.LevelDebug:
		return "Debug"
	case slog.LevelInfo:
		return "Information"
	case slog.LevelWarn:
		return "Warning"
	case slog.LevelError:
		return "Error"
	case slog.LevelError + 4:
		return "Critical"
	}
	return "Level(" + strconv.Itoa(int(level)) + ")"
}

// stderrWriter resolves os.Stderr on every write so
// tests can redirect it after the logger exists.
type stderrWriter struct{}

func (stderrWriter) Write(p []byte) (int, error) { return os.Stderr.Write(p) }

// Logger writes slog records gated by an atomic level.
// The zero value is silent; use New. Concurrency-safe.
type Logger struct {
	lv slog.LevelVar // handler level; SetLevel swaps it atomically
	s  *slog.Logger  // nil on the zero value: methods no-op
	f  *os.File      // owned log file, closed by Close
}

// New returns a Logger at Information level writing to
// stderr: operational messages show, traces stay off.
func New() *Logger { return newLogger(stderrWriter{}, slog.LevelInfo) }

// NewWriter returns a Logger at level writing to w.
func NewWriter(w io.Writer, level slog.Level) *Logger {
	return newLogger(w, level)
}

func newLogger(w io.Writer, level slog.Level) *Logger {
	l := &Logger{}
	l.lv.Set(level)
	l.s = slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: &l.lv}))
	return l
}

// OpenFile returns a Logger appending to the file at
// path; parents and the file are created when missing.
// Close releases it. There is no rotation: use logrotate.
func OpenFile(path string, level slog.Level) (*Logger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	l := newLogger(f, level)
	l.f = f
	return l, nil
}

// Close releases the log file when this Logger owns
// one; it must not race with logging calls.
func (l *Logger) Close() error {
	if l.f == nil {
		return nil
	}
	f := l.f
	l.f = nil
	return f.Close()
}

// SetLevel sets the level: records at or above it
// reach the sink.
func (l *Logger) SetLevel(level slog.Level) { l.lv.Set(level) }

// Level returns the current log level.
func (l *Logger) Level() slog.Level { return l.lv.Level() }

// Enabled reports whether Debug traces reach the sink.
func (l *Logger) Enabled() bool { return l.lv.Level() <= slog.LevelDebug }

// Logf logs a protocol trace at Debug level; fn is the
// short name of the calling function. Guard with Enabled.
func (l *Logger) Logf(format string, args ...any) {
	if l.s == nil {
		return
	}
	pc, _, _, ok := runtime.Caller(1)
	fn := "?"
	if ok {
		fn = shortName(pc)
	}
	l.s.Log(context.Background(), slog.LevelDebug, fmt.Sprintf(format, args...), "fn", fn)
}

// Debug logs a message at Debug level.
func (l *Logger) Debug(msg string, args ...any) {
	if l.s != nil {
		l.s.Debug(msg, args...)
	}
}

// Info logs an operational message at Information level.
func (l *Logger) Info(msg string, args ...any) {
	if l.s != nil {
		l.s.Info(msg, args...)
	}
}

// Warn logs a problem at Warning level.
func (l *Logger) Warn(msg string, args ...any) {
	if l.s != nil {
		l.s.Warn(msg, args...)
	}
}

// Error logs a failure at Error level.
func (l *Logger) Error(msg string, args ...any) {
	if l.s != nil {
		l.s.Error(msg, args...)
	}
}

// shortName reduces a runtime name to its short form:
// ".../client.(*Client).Connect" -> "Connect".
func shortName(pc uintptr) string {
	name := runtime.FuncForPC(pc).Name()
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.LastIndex(name, ")."); i >= 0 {
		return name[i+2:]
	}
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	return name
}
