// Package logging is the shared protocol logger for client,
// server, and router. Off by default; see Logger.
package logging

import (
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
)

// Logger gates protocol logging by slog.Level; the
// zero value is silent. Use New. Concurrency-safe.
type Logger struct {
	level int32 // stores a slog.Level value (int32)
}

// New returns a silent Logger; SetLevel(Debug) turns
// frame logging on.
func New() *Logger { return &Logger{level: int32(slog.LevelInfo)} }

// SetLevel sets the level: only levels below Info (e.g.
// LevelDebug) print; Info and above silence the logger.
func (l *Logger) SetLevel(level slog.Level) {
	atomic.StoreInt32(&l.level, int32(level))
}

// Level returns the current log level.
func (l *Logger) Level() slog.Level {
	return slog.Level(atomic.LoadInt32(&l.level))
}

// Enabled reports whether frame logging is on: true
// only for levels below Info (e.g. LevelDebug).
func (l *Logger) Enabled() bool {
	return atomic.LoadInt32(&l.level) < int32(slog.LevelInfo)
}

// Logf prints "[fn] message" to stderr; fn is the short
// name of the calling function. Guard with Enabled.
func (l *Logger) Logf(format string, args ...any) {
	if !l.Enabled() {
		return
	}
	pc, _, _, ok := runtime.Caller(1)
	fn := "?"
	if ok {
		fn = shortName(pc)
	}
	fmt.Fprintf(os.Stderr, "[%s] %s\n", fn, fmt.Sprintf(format, args...))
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
